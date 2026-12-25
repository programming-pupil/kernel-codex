package codemode

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
)

// engine runs one script. It knows the script, and nothing of who started
// it: what a script does that is not its own business, it asks of its world.
// All but arrive is for the goroutine that runs the script: a goja engine is
// for one goroutine at a time.
type engine struct {
	ctx    context.Context // once it is over, the script hears nothing more
	world  world
	vm     *goja.Runtime
	last   int // the script's last line
	tools  []tool
	limits Limits
	watch  *watch

	// The prelude's functions: a value as text; an error's stack;
	// JSON.parse; an Error.
	string, stack, parse, failure goja.Callable
	unseen                        []*goja.Promise // rejected, and nobody looks
	timers                        map[int]*timer  // those set, and not run yet (timer.go)
	lastTimer                     int
	calls                         []*pending // all it has made: a call's id is its place
	waiting                       int        // how many of them have no reply

	arrived chan struct{} // has something in it when came has
	mu      sync.Mutex    // guards came
	came    []arrival     // what the script has not got yet, in the order it came
}

// world is what there is for a script besides the language. In this process
// it is the script's run itself. Lesson 74: in a process of the script's own
// it is a pipe, with the run at the other end.
type world interface {
	show(text string)
	picture(dataURL string)
	// call starts the call id, of the tool that has that place among the
	// script's; its reply comes by engine.arrive. got says that the script has
	// it now, false that the script is not to have it: it is over.
	call(id, tool int, input string)
	got(id int) bool
	put(key, value string) (wrong string)
	get(key string) (value string, ok bool)
	notify(text string)
	handOver()
	// waits says that the script is about to wait: whatever it has said is to
	// be on its way by then.
	waits()
	// docs is what ALL_TOOLS is, as JSON.
	docs() string
	// unseen are the errors the script did not look at, before its end.
	unseen(errs []string)
}

// tool is what the engine knows of a Tool.
type tool struct {
	Name string
	Text bool
	Doc  bool // there is something to read of it
}

func newEngine(ctx context.Context, src string, tools []tool, limits Limits, w world, stop func(reason error)) *engine {
	return &engine{ctx: ctx, world: w, vm: goja.New(), last: lastLine(src), tools: tools, limits: limits,
		watch: &watch{limits: limits, stop: stop}, timers: map[int]*timer{}, arrived: make(chan struct{}, 1)}
}

// exited is what exit() stops the engine with: no catch sees it, and no
// finally.
type exited struct{}

// script runs src to its end.
func (e *engine) script(src string) error {
	defer e.stopTimers()
	prg, err := compile(src)
	if err != nil {
		return err
	}
	if err := e.prepare(); err != nil {
		return err
	}
	var main *goja.Promise
	err = e.under(func() error {
		v, err := e.vm.RunProgram(prg)
		if err == nil {
			main = v.Export().(*goja.Promise)
		}
		return err
	})
	for err == nil && main.State() == goja.PromiseStatePending { // it waits for a call, or a timer
		err = e.next()
	}
	if err == nil {
		err = e.settled(main)
	} else {
		err = e.ended(err)
	}
	var wrong *ScriptError
	if err == nil || errors.As(err, &wrong) { // not stopped: there is time
		e.lookBack(main)
	}
	return err
}

// settled says how the script ended, now that its promise is settled: what
// it returned is shown, what it threw is the error.
func (e *engine) settled(main *goja.Promise) error {
	if main.State() == goja.PromiseStateRejected {
		return e.thrown(main.Result())
	}
	if goja.IsUndefined(main.Result()) {
		return nil
	}
	err := e.under(func() error {
		s, err := e.string(goja.Undefined(), main.Result())
		if err == nil {
			e.world.show(s.String())
		}
		return err
	})
	if err != nil {
		return e.ended(err)
	}
	return nil
}

// errNobodySettles is a script that waits, and there is nothing to come.
var errNobodySettles = &ScriptError{Message: "the script waits for a promise that nothing will ever settle: no call is running"}

// under runs something of the script's, under the limits.
func (e *engine) under(f func() error) error {
	e.watch.on()
	defer e.watch.off()
	return f()
}

// ended says what an error of the engine's means: nil for exit().
func (e *engine) ended(err error) error {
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
		return e.thrown(ex.Value())
	}
	return err
}

// thrown is what the script threw, and did not catch, as an error.
func (e *engine) thrown(v goja.Value) error {
	var said, stack goja.Value
	err := e.under(func() (err error) {
		if said, err = e.string(goja.Undefined(), v); err == nil {
			stack, err = e.stack(goja.Undefined(), v)
		}
		return err
	})
	if err != nil { // the error is one that throws as it is looked at
		return &ScriptError{Message: "the script threw something that cannot be shown"}
	}
	return &ScriptError{Message: said.String(), Lines: places(stack.String(), e.last)}
}

//go:embed prelude.js
var preludeSource string

var prelude = goja.MustCompile("prelude", preludeSource, true)

// prepare makes the engine ready for a script. Go gives it functions, and
// nothing else: a value of Go's own, put in as it is, would be an object
// whose fields and methods the script could use.
func (e *engine) prepare() error {
	e.vm.SetMaxCallStackSize(e.limits.Depth)
	v, err := e.vm.RunProgram(prelude)
	if err != nil {
		return fmt.Errorf("codemode: prelude: %w", err)
	}
	setUp, _ := goja.AssertFunction(v)
	fn := func(f func(args []goja.Value)) goja.Value {
		return e.vm.ToValue(func(c goja.FunctionCall) goja.Value { f(c.Arguments); return goja.Undefined() })
	}
	tools := make([]any, len(e.tools))
	docs := goja.Undefined()
	for i, t := range e.tools {
		if t.Doc {
			docs = e.vm.ToValue(e.world.docs)
		}
		o := e.vm.NewObject()
		if err := errors.Join(o.Set("name", t.Name), o.Set("text", t.Text)); err != nil {
			return err
		}
		tools[i] = o
	}
	e.vm.SetPromiseRejectionTracker(e.track)
	made, err := setUp(goja.Undefined(), e.vm.NewArray(tools...), e.vm.ToValue(e.call),
		fn(func(a []goja.Value) { e.world.show(a[0].String()) }),
		fn(func(a []goja.Value) { e.world.picture(a[0].String()) }),
		fn(func([]goja.Value) { e.vm.Interrupt(exited{}) }),
		e.vm.ToValue(maxString), e.vm.ToValue(maxArray), e.vm.ToValue(maxLevels), docs,
		e.vm.ToValue(e.setTimeout), fn(func(a []goja.Value) { e.clearTimeout(a[0]) }), fn(func([]goja.Value) { e.world.handOver() }),
		e.vm.ToValue(e.store), e.vm.ToValue(e.load), fn(func(a []goja.Value) { e.world.notify(a[0].String()) }))
	if err != nil {
		return fmt.Errorf("codemode: prelude: %w", err)
	}
	fns := made.ToObject(e.vm)
	e.string, _ = goja.AssertFunction(fns.Get("string"))
	e.stack, _ = goja.AssertFunction(fns.Get("stack"))
	e.parse, _ = goja.AssertFunction(fns.Get("parse"))
	e.failure, _ = goja.AssertFunction(fns.Get("failure"))
	return nil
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

// pending is a call as the script has it: a promise.
type pending struct {
	name   string
	at     string
	settle func(value any, failed bool) error
}

// call is what tools.name(input) comes to, i being the tool: it starts the
// call, and gives the script the promise of its result.
func (e *engine) call(fc goja.FunctionCall) goja.Value {
	i := int(fc.Argument(0).ToInteger())
	p, resolve, reject := e.vm.NewPromise()
	input := fc.Argument(1).String()
	c := &pending{name: e.tools[i].Name, at: e.here(), settle: func(v any, failed bool) error {
		if failed {
			return reject(v)
		}
		return resolve(v)
	}}
	if len(e.calls) >= e.limits.Calls {
		_ = reject(e.error(fmt.Sprintf("a script makes %d calls at most: do the rest in another", e.limits.Calls), c.at))
		return e.vm.ToValue(p)
	}
	if len(input) > maxPayload {
		_ = reject(e.error(fmt.Sprintf("%s: the input is %s, more than %s", c.name, size(len(input)), size(maxPayload)), c.at))
		return e.vm.ToValue(p)
	}
	e.calls = append(e.calls, c)
	e.waiting++
	// Whoever runs the call may let the script wait for its turn: that is
	// no time it computes.
	e.watch.off()
	defer e.watch.on()
	e.world.call(len(e.calls)-1, i, input)
	return e.vm.ToValue(p)
}

// arrival is something the script waits for: reply, the reply of the call
// id, or that the time of timer has come.
type arrival struct {
	id    int
	reply Reply
	timer *timer
}

// arrive puts a in the script's way.
func (e *engine) arrive(a arrival) {
	e.mu.Lock()
	e.came = append(e.came, a)
	e.mu.Unlock()
	select {
	case e.arrived <- struct{}{}:
	default: // it has been told, and will find them all
	}
}

// next waits for something to arrive, and gives it to the script, which
// goes on till it waits again. An error is the engine's, or that nothing can
// come.
func (e *engine) next() error {
	for {
		// A call that ctx stopped has failed, but the script is not to
		// hear of it: it would catch the error, and go on.
		if e.ctx.Err() != nil {
			return context.Cause(e.ctx)
		}
		e.mu.Lock()
		var a arrival
		some := len(e.came) > 0
		if some {
			a, e.came = e.came[0], e.came[1:]
		}
		e.mu.Unlock()
		switch {
		case some && a.timer != nil:
			return e.under(func() error { return e.fire(a.timer) })
		case some:
			e.waiting--
			if !e.world.got(a.id) {
				return context.Canceled
			}
			return e.under(func() error { return e.give(e.calls[a.id], a.reply) })
		case e.waiting == 0 && len(e.timers) == 0:
			return errNobodySettles
		}
		e.world.waits()
		select {
		case <-e.arrived:
		case <-e.ctx.Done():
		}
	}
}

// give settles c's promise. What waits for it runs, before give returns.
func (e *engine) give(c *pending, reply Reply) error {
	if reply.Failed {
		return c.settle(e.error(c.name+": "+reply.Text, c.at), true)
	}
	if reply.Data != nil {
		if v, err := e.parse(goja.Undefined(), e.vm.ToValue(string(reply.Data))); err == nil {
			return c.settle(v, false)
		}
	}
	return c.settle(reply.Text, false)
}

// error is an Error of the script's, made where at says.
func (e *engine) error(message, at string) goja.Value {
	v, err := e.failure(goja.Undefined(), e.vm.ToValue(message), e.vm.ToValue(at))
	if err != nil {
		return e.vm.ToValue(message)
	}
	return v
}

// here is the place in the script that is running, written as goja writes
// the stack of an error (frame).
func (e *engine) here() string {
	var b strings.Builder
	for _, f := range e.vm.CaptureCallStack(0, nil) {
		if f.SrcName() == source {
			p := f.Position()
			fmt.Fprintf(&b, "\tat %s:%d:%d(0)\n", source, p.Line, p.Column)
		}
	}
	return b.String()
}

// track keeps the promises that were rejected while nobody looked. Many
// are looked at a moment later: the script starts two calls, and awaits
// one after the other.
func (e *engine) track(p *goja.Promise, op goja.PromiseRejectionOperation) {
	if op == goja.PromiseRejectionReject {
		e.unseen = append(e.unseen, p)
	} else {
		e.unseen = slices.DeleteFunc(e.unseen, func(q *goja.Promise) bool { return p == q })
	}
}

// lookBack says what the script did not look at. main is
// its own promise, which settled looks at.
func (e *engine) lookBack(main *goja.Promise) {
	var said []string
	for _, p := range e.unseen {
		if p != main {
			said = append(said, e.thrown(p.Result()).Error())
		}
	}
	e.world.unseen(said)
}

// store and load are the script's, as the prelude calls them: the value is
// JSON by now.
func (e *engine) store(fc goja.FunctionCall) goja.Value {
	return e.vm.ToValue(e.world.put(fc.Argument(0).String(), fc.Argument(1).String()))
}

func (e *engine) load(fc goja.FunctionCall) goja.Value {
	if v, ok := e.world.get(fc.Argument(0).String()); ok {
		return e.vm.ToValue(v)
	}
	return goja.Undefined()
}
