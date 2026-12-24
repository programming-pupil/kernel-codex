package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 70: a call that makes calls. The model writes a script; the tool
// that runs it is a call like any other, and while it runs it calls the
// other tools itself. Those calls go through here, not from one tool to
// another behind the engine's back: they wait for each other like the
// model's own, the caller hears of each (ToolStarted, ToolDone, with
// Parent), and they stop with the turn. Only the history has nothing of
// them: their results are the script's, and what the model reads is what
// the script makes of them.

// NestedAtOnce is how many of the calls one call makes run at the same
// time; the others wait. The model asks for a few at a time, a script for
// three hundred in one line. Codex sets no such number.
const NestedAtOnce = 8

// ErrNoNesting is Nested asked outside of a call, or in a call that is
// nested already.
var ErrNoNesting = errors.New("only a call of the model's may make calls")

// Nested has the turn run item, for the call that ctx was given to; ctx, or
// one made of it, ends the call. It returns once the turn has it, and wait
// then waits for the result; success is what the tool's runner said. item's
// CallID is the engine's to give: the caller's, and a number.
//
// The calls of one call are a queue of their own. They start in the order
// asked; one whose tool runs alone (Config.Parallel) runs alone among them.
// They do not wait for the call that makes them: it waits for them, and
// both would wait for ever. So that nothing else runs meanwhile, the tool
// that makes calls should be one that runs alone.
//
// Once ctx ends, wait returns soon, whatever the tool does. A tool that
// makes calls waits for all of them before it returns.
//
// Codex runs them the same way: the calls of a cell go through a
// ToolCallRuntime of their own, with a lock of its own
// (core/src/tools/code_mode/delegate.rs).
func Nested(ctx context.Context, item codexapi.Item) (wait func() (out codexapi.Result, success bool), err error) {
	from, _ := ctx.Value(callerKey{}).(*caller)
	if from == nil || from.call.parent != nil {
		return nil, ErrNoNesting
	}
	r := from.round
	c := &call{item: item, parent: from.call, ctx: ctx, replied: make(chan finished, 1),
		parallel: r.cfg.Parallel != nil && r.cfg.Parallel(item.QualifiedName())}
	never := func() (codexapi.Result, bool) { return codexapi.Result{Text: abortedBeforeDispatch}, false }
	select {
	case r.asked <- c:
	case <-ctx.Done():
		return never, nil
	case <-r.stop:
		return never, nil
	}
	return func() (codexapi.Result, bool) {
		select {
		case f := <-c.replied:
			return f.output, f.ok()
		case <-r.stop:
			return never()
		}
	}, nil
}

// caller is what the context of a call knows: which it is, of which round.
type caller struct {
	round *round
	call  *call
}

type callerKey struct{}

// ok says whether the call succeeded. A runner that does not say (RunTool)
// leaves it to the words every failure starts with.
func (f finished) ok() bool {
	if f.success != nil {
		return *f.success
	}
	return !f.aborted && !strings.HasPrefix(f.output.Text, "error:")
}

// nest takes a call in that another one makes.
func (r *round) nest(c *call) {
	c.parent.made++
	c.item.CallID = fmt.Sprintf("%s-%d", c.parent.item.CallID, c.parent.made)
	r.nested.calls = append(r.nested.calls, c)
	r.nested.admit(r.startNested)
}

// startNested starts c, if it is still wanted: the script may be over, and
// the turn, by the time it is c's turn.
func (r *round) startNested(c *call) bool {
	if c.ctx.Err() != nil {
		c.replied <- finished{c: c, output: codexapi.Result{Text: abortedBeforeDispatch}, aborted: true}
		return false
	}
	r.start(c)
	return true
}

// finishNested gives c's result to the call that made it, and lets the
// next ones start. The history does not get it.
func (r *round) finishNested(f finished) {
	r.nested.leave(f.c)
	r.cfg.notify(ToolDone{Call: f.c.item, Parent: f.c.parent.item.CallID, Output: f.output.String(), Parts: f.output.Parts,
		Aborted: f.aborted, Success: f.success})
	f.c.replied <- f
	r.nested.admit(r.startNested)
}

// untilStopped is a nested call's result, or that it was stopped as soon
// as its ctx ends: the one that made it waits for this, and the turn for
// that one. A tool that finishes its calls itself is waited for (Lesson
// 49).
func (r *round) untilStopped(ctx context.Context, c *call) finished {
	done := make(chan finished, 1)
	go func() { done <- r.result(ctx, c) }()
	select {
	case f := <-done:
		return f
	case <-ctx.Done():
	}
	if fin := r.cfg.FinishesOnCancel; fin != nil && fin(c.item.QualifiedName()) {
		return <-done
	}
	select {
	case f := <-done: // it was done, just then
		return f
	default:
		return finished{c: c, output: codexapi.Result{Text: abortedAfter(time.Since(c.started))}, aborted: true}
	}
}

// gate lets calls start in the order they are in: a call that runs alone
// waits until nothing runs, and while it waits or runs, the calls after it
// wait too.
type gate struct {
	calls   []*call // in the order they were asked for
	next    int     // calls[next] is the first that has not started
	running int     // calls started, not finished
	alone   bool    // a call that runs alone is running
	most    int     // as many at once at most; 0: any number
}

// admit starts the calls that may start now. start returns false for one
// that is not to run after all.
func (g *gate) admit(start func(*call) bool) {
	for g.next < len(g.calls) {
		c := g.calls[g.next]
		if g.alone || !c.parallel && g.running > 0 || g.most > 0 && g.running >= g.most {
			return
		}
		g.next++
		if start(c) {
			g.running++
			g.alone = !c.parallel
		}
	}
}

// leave takes c, which ran, out again.
func (g *gate) leave(c *call) {
	g.running--
	if !c.parallel {
		g.alone = false
	}
}
