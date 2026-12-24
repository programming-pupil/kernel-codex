package codemode

import (
	"cmp"
	"context"
	_ "embed"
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
	// Limits is what it may use up; a field left at 0 is DefaultLimits'.
	Limits Limits
}

// Outcome is what came of a script.
type Outcome struct {
	// Shown is what it gave text() and image(), in order, and last what it
	// returned, if anything: all the model gets to read of it.
	Shown []codexapi.ContentPart
	// Omitted is how many bytes of text it showed beyond Limits.Shown.
	Omitted int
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
// The script runs in a goroutine of its own. If it does not stop when it
// is told to, Run returns without it: it is in a function of the
// language's, say a regular expression that tries every way there is, and
// goes on by itself until that returns. What it does then goes nowhere.
func Run(ctx context.Context, s Script) Outcome {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &run{ctx: ctx, vm: goja.New(), limits: s.Limits.orDefault(), stuck: make(chan struct{})}
	r.watch = &watch{limits: r.limits, stop: r.stop}
	done := make(chan error, 1)
	go func() { done <- r.script(s.Source) }()
	select {
	case r.out.Err = <-done:
	case <-ctx.Done():
		r.vm.Interrupt(ctx.Err())
		r.end(ctx.Err())
	case <-r.stuck:
		r.end(r.why)
	}
	return r.out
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
	limits Limits
	watch  *watch
	string goja.Callable // the prelude's: a value as text

	stuck chan struct{} // closed when the script was told to stop, and has not
	why   error         // what it was told; set before stuck is closed

	mu   sync.Mutex // guards what is below: Run may go on without the script
	out  Outcome
	over bool // Run has returned, or is about to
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

// end closes the outcome: what the script still does is not in it.
func (r *run) end(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.over, r.out.Err = true, err
}

// script runs src to its end.
func (r *run) script(src string) error {
	prg, err := compile(src)
	if err != nil {
		return err
	}
	if err := r.prepare(); err != nil {
		return err
	}
	var v goja.Value
	if err := r.engine(func() (err error) { v, err = r.vm.RunProgram(prg); return err }); err != nil {
		return r.ended(err)
	}
	main := v.Export().(*goja.Promise)
	switch main.State() {
	case goja.PromiseStatePending:
		return errNobodySettles
	case goja.PromiseStateRejected:
		return r.thrown(main.Result())
	}
	if v := main.Result(); !goja.IsUndefined(v) {
		return r.engine(func() error {
			s, err := r.string(goja.Undefined(), v)
			if err == nil {
				r.show(s.String())
			}
			return err
		})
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

// ended says what an error of the engine's means: it was stopped, or the
// script threw something.
func (r *run) ended(err error) error {
	var stopped *goja.InterruptedError
	var deep *goja.StackOverflowError
	var ex *goja.Exception
	switch {
	case errors.As(err, &stopped):
		if _, ok := stopped.Value().(exited); ok {
			return nil
		}
		return stopped.Value().(error)
	case errors.As(err, &deep):
		return &ScriptError{Message: tooDeep}
	case errors.As(err, &ex):
		return r.thrown(ex.Value())
	}
	return err
}

// thrown is what the script threw, and did not catch, as an error.
func (r *run) thrown(v goja.Value) error {
	var said, stack string
	err := r.engine(func() error {
		s, err := r.string(goja.Undefined(), v)
		if err != nil {
			return err
		}
		said = s.String()
		if o, ok := v.(*goja.Object); ok && o.ClassName() == "Error" {
			stack = o.Get("stack").String()
		}
		return nil
	})
	if err != nil { // the error is one that throws as it is looked at
		return &ScriptError{Message: "the script threw something that cannot be shown"}
	}
	return &ScriptError{Message: said, Lines: lines(stack)}
}

// show adds text to what the script shows, as far as there is room.
func (r *run) show(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.over {
		return
	}
	room := r.limits.Shown
	for _, p := range r.out.Shown {
		room -= len(p.Text)
	}
	if r.out.Omitted > 0 { // no hole in the middle: what is there is the start
		room = 0
	}
	if len(text) > room {
		cut := strings.ToValidUTF8(text[:max(room, 0)], "")
		r.out.Omitted += len(text) - len(cut)
		text = cut
		if text == "" {
			return
		}
	}
	r.out.Shown = append(r.out.Shown, codexapi.TextPart(text))
}

func (r *run) picture(dataURL string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.over {
		r.out.Shown = append(r.out.Shown, codexapi.ImagePart(dataURL))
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
	str, err := setUp(goja.Undefined(),
		fn(func(a []goja.Value) { r.show(a[0].String()) }),
		fn(func(a []goja.Value) { r.picture(a[0].String()) }),
		fn(func([]goja.Value) { r.vm.Interrupt(exited{}) }),
		r.vm.ToValue(maxString), r.vm.ToValue(maxArray))
	if err != nil {
		return fmt.Errorf("codemode: prelude: %w", err)
	}
	r.string, _ = goja.AssertFunction(str)
	return nil
}

// A script is run as an async function, called at once: the engine knows
// no await outside of one. What comes before the script is on its first
// line, so that the lines of the errors are the script's own.
const (
	before = `(async () => {"use strict"; `
	after  = "\n})()"
)

// compile reads src, and says where it is no JavaScript.
//
// The parser is told to leave source maps alone: by default a comment,
// //# sourceMappingURL=…, has goja open the file it names.
func compile(src string) (*goja.Program, error) {
	if len(src) > maxSource {
		return nil, &ScriptError{Message: fmt.Sprintf("the script is %d bytes long, more than %d: put data in files, not in the script", len(src), maxSource)}
	}
	if strings.TrimSpace(src) == "" {
		return nil, &ScriptError{Message: "the script is empty"}
	}
	tree, err := parser.ParseFile(nil, "exec", before+src+after, 0, parser.WithDisableSourceMaps)
	var errs parser.ErrorList
	if errors.As(err, &errs) && len(errs) > 0 {
		e := &ScriptError{Message: "SyntaxError: " + errs[0].Message}
		if p := errs[0].Position; p.Line <= strings.Count(src, "\n")+1 {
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

// lines are the places of the script in stack, an error's, but for the
// last: that is where Run called it.
func lines(stack string) []string {
	var at []string
	for _, m := range frame.FindAllStringSubmatch(stack, -1) {
		line, _ := strconv.Atoi(m[1])
		col, _ := strconv.Atoi(m[2])
		at = append(at, place(line, col))
	}
	if len(at) > 0 {
		at = at[:len(at)-1]
	}
	return at[:min(len(at), 5)]
}

// place is where the engine says something is, as the script's writer
// counts.
func place(line, col int) string {
	if line == 1 {
		col -= len(before)
	}
	return fmt.Sprintf("at line %d, column %d", line, col)
}
