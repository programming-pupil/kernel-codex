package codemode

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Script is one run of a piece of JavaScript.
type Script struct {
	// Source is what the model wrote: the body of an async function, in
	// strict mode. await works in it, and so does return.
	Source string
	// Tools are what it may call, as functions of the object tools.
	Tools []Tool
	// Limits is what it may use up; a field left at 0 is DefaultLimits'.
	Limits Limits
	// Store is what it finds of earlier scripts, and leaves for later ones
	// (Lesson 73); nil: nothing, and nobody.
	Store *Store
	// Notify gets what the script says with notify() while nobody waits for
	// it: whoever waits (Cell.Wait) gets it with what the script shows. nil:
	// it is always shown. The script stands still until it returns. Lesson 73.
	Notify func(text string)
}

// Outcome is what came of a script.
type Outcome struct {
	// Shown is what it gave text() and image(), in order, and last what it
	// returned, if anything: all the model gets to read of it.
	Shown []codexapi.ContentPart
	// Omitted is how many bytes of text it showed beyond Limits.Shown. They
	// are not in Shown, where a line says so: what is, is the start and the
	// end (Lesson 72). Unkept is how many pictures are not, beyond twenty.
	Omitted, Unkept int
	// Calls are the calls it made, in order.
	Calls []Called
	// Unseen are the errors nobody looked at: a call that failed, or
	// something thrown in an async function, that the script neither
	// awaited nor caught.
	Unseen []string
	// Stored is what it stored, the last value of each key; Missed are the
	// keys it looked for that have nothing. Lesson 73.
	Stored []Stored
	Missed []string
	// Quiet is how many times it said something with notify() that did not go
	// out at once, beyond twenty: it is in Shown. Lesson 73.
	Quiet int
	// Err says why it did not get to its end; nil: it did, or called
	// exit(). A *ScriptError is the script's own fault, ctx's error the
	// caller's doing, any other a limit.
	Err error
}

// ScriptError is an error in the script, or one it threw and did not
// catch: the words, and the lines of the script it went through, for
// whoever is to put it right.
type ScriptError struct {
	Message string
	Lines   []string // "at line 3, column 7", the innermost first
}

func (e *ScriptError) Error() string {
	return strings.Join(append([]string{e.Message}, e.Lines...), "\n    ")
}

// Run runs s until it is over, one of its limits is reached, or ctx ends.
// It never fails: what went wrong is in the Outcome, with what the script
// had shown by then.
//
// Every call the script made is over when Run returns: one it did not wait
// for runs to its end all the same, and its Called says Late. Killed half
// way, it would leave who knows what behind. Only ctx stops the calls.
//
// The script runs in a goroutine of its own. If it does not stop when it
// is told to, Run returns without it: it is in a function of the
// language's, say a regular expression that tries every way there is, and
// goes on by itself until that returns. What it does then goes nowhere.
func Run(ctx context.Context, s Script) Outcome {
	c := Start(ctx, s)
	<-c.over
	out, _ := c.Take()
	return out
}

func (l Limits) orDefault() Limits {
	d := DefaultLimits
	return Limits{Busy: cmp.Or(l.Busy, d.Busy), Memory: cmp.Or(l.Memory, d.Memory), Depth: cmp.Or(l.Depth, d.Depth),
		Calls: cmp.Or(l.Calls, d.Calls), Shown: cmp.Or(l.Shown, d.Shown)}
}

// run is a script running. What is the engine's, only the script's
// goroutine touches: an engine is for one goroutine at a time.
type run struct {
	ctx    context.Context
	vm     *goja.Runtime
	last   int // the script's last line
	tools  []Tool
	limits Limits
	watch  *watch
	kept   *Store            // Lesson 73, as the next
	tell   func(text string) // Script.Notify

	// The prelude's functions: a value as text; an error's stack;
	// JSON.parse; an Error.
	string, stack, parse, failure goja.Callable
	unseen                        []*goja.Promise // rejected, and nobody looks
	timers                        map[int]*timer  // those set, and not run yet (timer.go)
	lastTimer                     int

	stuck chan struct{} // closed when the script was told to stop, and has not
	why   error         // what it was told; set before stuck is closed

	arrived chan struct{}  // has something in it when came has
	yield   chan bool      // has something in it when the script asks to be looked at: true, for it said something
	running sync.WaitGroup // the calls that have no reply yet

	mu      sync.Mutex // guards what is below: others may look, and go on without the script
	out     Outcome    // what is known of it at the end: Err, Unseen
	shown   shown      // since it was last taken
	stored  []Stored   // since it was last taken
	missed  []string   // keys it looked for, and found nothing
	looked  bool       // somebody waits for it, or is about to, and will Take
	notices int        // how often it said notify()
	quiet   int        // of those, how many were too many, since it was last taken
	calls   []*call
	came    []arrival // what the script has not got yet, in the order it came
	waiting int       // how many calls have no reply
	closed  bool      // the script is over, or left behind: no more calls, nothing more shown
	final   bool      // so are its calls: out is what came of it
}

// exited is what exit() stops the engine with: no catch sees it, and no
// finally.
type exited struct{}

// stop ends the script from outside, for reason.
func (r *run) stop(reason error) {
	r.vm.Interrupt(reason)
	r.why = reason
	time.AfterFunc(grace, func() { close(r.stuck) })
}

// end closes the outcome: what the script still does is not in it. It
// waits for the calls.
func (r *run) end(err error) {
	r.mu.Lock()
	r.closed, r.out.Err = true, err
	r.mu.Unlock()
	r.running.Wait() // none is added once closed is set
	r.mu.Lock()
	r.final = true
	r.mu.Unlock()
}

// script runs src to its end.
func (r *run) script(src string) error {
	defer r.stopTimers()
	prg, err := compile(src)
	if err != nil {
		return err
	}
	if err := r.prepare(); err != nil {
		return err
	}
	var main *goja.Promise
	err = r.engine(func() error {
		v, err := r.vm.RunProgram(prg)
		if err == nil {
			main = v.Export().(*goja.Promise)
		}
		return err
	})
	for err == nil && main.State() == goja.PromiseStatePending { // it waits for a call, or a timer
		err = r.next()
	}
	if err == nil {
		err = r.settled(main)
	} else {
		err = r.ended(err)
	}
	var wrong *ScriptError
	if err == nil || errors.As(err, &wrong) { // not stopped: there is time
		r.lookBack(main)
	}
	return err
}

// settled says how the script ended, now that its promise is settled: what
// it returned is shown, what it threw is the error.
func (r *run) settled(main *goja.Promise) error {
	if main.State() == goja.PromiseStateRejected {
		return r.thrown(main.Result())
	}
	if goja.IsUndefined(main.Result()) {
		return nil
	}
	err := r.engine(func() error {
		s, err := r.string(goja.Undefined(), main.Result())
		if err == nil {
			r.show(s.String())
		}
		return err
	})
	if err != nil {
		return r.ended(err)
	}
	return nil
}

// errNobodySettles is a script that waits, and there is nothing to come.
var errNobodySettles = &ScriptError{Message: "the script waits for a promise that nothing will ever settle: no call is running"}

// engine has the engine run something of the script's, under the limits.
func (r *run) engine(f func() error) error {
	r.watch.on()
	defer r.watch.off()
	return f()
}

// ended says what an error of the engine's means: nil for exit().
func (r *run) ended(err error) error {
	var stopped *goja.InterruptedError
	var deep *goja.StackOverflowError
	var ex *goja.Exception
	switch {
	case errors.As(err, &stopped):
		reason, _ := stopped.Value().(error) // not exited{}
		return reason
	case errors.As(err, &deep):
		return &ScriptError{Message: tooDeep}
	case errors.As(err, &ex):
		return r.thrown(ex.Value())
	}
	return err
}

// thrown is what the script threw, and did not catch, as an error.
func (r *run) thrown(v goja.Value) error {
	var said, stack goja.Value
	err := r.engine(func() (err error) {
		if said, err = r.string(goja.Undefined(), v); err == nil {
			stack, err = r.stack(goja.Undefined(), v)
		}
		return err
	})
	if err != nil { // the error is one that throws as it is looked at
		return &ScriptError{Message: "the script threw something that cannot be shown"}
	}
	return &ScriptError{Message: said.String(), Lines: places(stack.String(), r.last)}
}

// show adds text to what the script shows.
func (r *run) show(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.shown.text(text)
	}
}

func (r *run) picture(dataURL string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.shown.picture(dataURL)
	}
}

//go:embed prelude.js
var preludeSource string

var prelude = goja.MustCompile("prelude", preludeSource, true)

// prepare makes the engine ready for a script. Go gives it functions, and
// nothing else: a value of Go's own, put in as it is, would be an object
// whose fields and methods the script could use.
func (r *run) prepare() error {
	r.vm.SetMaxCallStackSize(r.limits.Depth)
	v, err := r.vm.RunProgram(prelude)
	if err != nil {
		return fmt.Errorf("codemode: prelude: %w", err)
	}
	setUp, _ := goja.AssertFunction(v)
	fn := func(f func(args []goja.Value)) goja.Value {
		return r.vm.ToValue(func(c goja.FunctionCall) goja.Value { f(c.Arguments); return goja.Undefined() })
	}
	tools := make([]any, len(r.tools))
	docs := goja.Undefined()
	for i, t := range r.tools {
		if t.Doc != nil {
			docs = r.vm.ToValue(r.docs)
		}
		o := r.vm.NewObject()
		if err := errors.Join(o.Set("name", t.Name), o.Set("text", t.Text)); err != nil {
			return err
		}
		tools[i] = o
	}
	r.vm.SetPromiseRejectionTracker(r.track)
	made, err := setUp(goja.Undefined(), r.vm.NewArray(tools...), r.vm.ToValue(r.call),
		fn(func(a []goja.Value) { r.show(a[0].String()) }),
		fn(func(a []goja.Value) { r.picture(a[0].String()) }),
		fn(func([]goja.Value) { r.vm.Interrupt(exited{}) }),
		r.vm.ToValue(maxString), r.vm.ToValue(maxArray), r.vm.ToValue(maxLevels), docs,
		r.vm.ToValue(r.setTimeout), fn(func(a []goja.Value) { r.clearTimeout(a[0]) }), fn(func([]goja.Value) { r.handOver() }),
		r.vm.ToValue(r.store), r.vm.ToValue(r.load), fn(func(a []goja.Value) { r.notify(a[0].String()) }))
	if err != nil {
		return fmt.Errorf("codemode: prelude: %w", err)
	}
	fns := made.ToObject(r.vm)
	r.string, _ = goja.AssertFunction(fns.Get("string"))
	r.stack, _ = goja.AssertFunction(fns.Get("stack"))
	r.parse, _ = goja.AssertFunction(fns.Get("parse"))
	r.failure, _ = goja.AssertFunction(fns.Get("failure"))
	return nil
}

// docs is what ALL_TOOLS is, as JSON: the prelude asks once, the first time
// the script says ALL_TOOLS. Most never do, and need not wait for it.
func (r *run) docs() string {
	type doc struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	docs := []doc{}
	for _, t := range r.tools {
		if t.Doc != nil {
			docs = append(docs, doc{t.Name, t.Doc()})
		}
	}
	b, _ := json.Marshal(docs) // two strings each
	return string(b)
}

// A script is run as an async function, called at once: the engine knows
// no await outside of one. What comes before the script is on its first
// line, so that the lines of the errors are the script's own.
const (
	source = "exec" // what the engine calls the script, in its errors
	before = `(async () => {"use strict"; `
	after  = "\n})()"
)

func lastLine(src string) int { return strings.Count(src, "\n") + 1 }

// compile reads src, and says where it is no JavaScript.
//
// The parser is told to leave source maps alone. By default goja opens the
// file that a comment on the last line names, //# sourceMappingURL=…. The
// last line here is not the script's, so there would be none; but what a
// script may open is not to hang on that.
func compile(src string) (*goja.Program, error) {
	if len(src) > maxSource {
		return nil, &ScriptError{Message: fmt.Sprintf("the script is %d bytes long, more than %d: put data in files, not in the script", len(src), maxSource)}
	}
	if strings.TrimSpace(src) == "" {
		return nil, &ScriptError{Message: "the script is empty"}
	}
	tree, err := parser.ParseFile(nil, source, before+src+after, 0, parser.WithDisableSourceMaps)
	var errs parser.ErrorList
	if errors.As(err, &errs) && len(errs) > 0 {
		e := &ScriptError{Message: "SyntaxError: " + errs[0].Message}
		if p := errs[0].Position; p.Line <= lastLine(src) {
			e.Lines = []string{place(p.Line, p.Column)}
		} else {
			e.Message = "SyntaxError: the script ends too soon, something is not closed"
		}
		return nil, e
	} else if err != nil {
		return nil, &ScriptError{Message: "SyntaxError: " + err.Error()}
	}
	// One that closes the function it is in, and goes on after it.
	if len(tree.Body) != 1 {
		return nil, &ScriptError{Message: "SyntaxError: Unexpected token }"}
	}
	if _, ok := tree.Body[0].(*ast.ExpressionStatement); !ok {
		return nil, &ScriptError{Message: "SyntaxError: Unexpected token }"}
	}
	prg, err := goja.CompileAST(tree, true)
	if err != nil {
		var bad *goja.CompilerSyntaxError
		if errors.As(err, &bad) {
			return nil, &ScriptError{Message: "SyntaxError: " + bad.Message}
		}
		return nil, &ScriptError{Message: "SyntaxError: " + err.Error()}
	}
	return prg, nil
}

// frame is a line of an error's stack that is in the script: "at f
// (exec:3:7(12))", or without the f. What is in brackets last is the
// engine's own.
var frame = regexp.MustCompile(`(?m)^\s*at .*\bexec:(\d+):(\d+)\(\d+\)`)

// places are where in the script an error went through, from its stack,
// the innermost first, five at most. The script is as many lines long as
// last says: what is below is where Run calls it.
func places(stack string, last int) []string {
	var at []string
	for _, m := range frame.FindAllStringSubmatch(stack, -1) {
		line, _ := strconv.Atoi(m[1])
		col, _ := strconv.Atoi(m[2])
		if line <= last && len(at) < 5 {
			at = append(at, place(line, col))
		}
	}
	return at
}

// place is where the engine says something is, as the script's writer
// counts.
func place(line, col int) string {
	if line == 1 {
		col -= len(before)
	}
	return fmt.Sprintf("at line %d, column %d", line, col)
}
