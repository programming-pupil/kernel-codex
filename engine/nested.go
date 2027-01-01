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
// one made of it, ends the call. It returns once the call is in line, and
// wait then waits for the result; success is what the tool's runner said.
// item's CallID is the engine's to give: the caller's, and a number.
//
// The calls wait for each other, and for the model's, on the session's
// Floor. They do not wait for the call that makes them: it waits for them,
// and both would wait for ever. So a call that makes calls has no place on
// the floor: it never takes one if its tool says so (Config.MakesCalls),
// and gives it up here if not. So that no other call of the same reply runs
// meanwhile, the tool should be one that runs alone.
//
// Once ctx ends, wait returns soon, whatever the tool does. The turn waits
// for the calls its calls have made, unless they were made under a ctx that
// outlives them (Outlive).
//
// Codex runs them the same way: the calls of a cell go through a
// ToolCallRuntime of their own (core/src/tools/code_mode/delegate.rs).
func Nested(ctx context.Context, item codexapi.Item) (wait func() (out codexapi.Result, success bool), err error) {
	from, _ := ctx.Value(callerKey{}).(*caller)
	if from == nil || from.call.parent != nil {
		return nil, ErrNoNesting
	}
	r, f := from.round, from.round.cfg.Floor
	if p := from.call.place; p != nil {
		f.leave(p)
	}
	c := &call{item: item, parent: from.call, ctx: ctx, replied: make(chan finished, 1),
		parallel: r.cfg.Parallel != nil && r.cfg.Parallel(item.QualifiedName())}
	if c.outlives, _ = ctx.Value(outlivesKey{}).(bool); !c.outlives {
		r.left.Add(1)
	}
	c.place = &place{nested: true, parallel: c.parallel, ctx: ctx, start: func() { r.beginNested(c) }, never: func() {
		c.replied <- finished{c: c, output: codexapi.Result{Text: abortedBeforeDispatch}, aborted: true}
		r.leftOne(c)
	}}
	f.mu.Lock()
	c.parent.made++
	c.item.CallID = fmt.Sprintf("%s-%d", c.parent.item.CallID, c.parent.made)
	f.enter(c.place)
	f.mu.Unlock()
	// One that still waits when ctx ends hears of it at once, not when it is
	// its turn: between turns that may be tomorrow.
	forget := context.AfterFunc(ctx, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if c.place.state == waiting {
			f.leaves(c.place)
			f.admit()
		}
	})
	return func() (codexapi.Result, bool) {
		defer forget()
		d := <-c.replied
		return d.output, d.ok()
	}, nil
}

// Outlive is ctx, the context of a call, for calls that may go on when that
// one is over, and its turn: the end of neither stops them, and the turn
// does not wait for them. What they are told of the turn, and who hears of
// them (Config.Notify), stays as it was: they are calls of the turn that
// the script was started in, with its tools and its settings. Whoever makes
// calls under it has to end them. Lesson 72.
//
// Codex does the same: yielded_code_mode_tool_callbacks_keep_their_
// originating_step (core/tests/suite/code_mode.rs).
func Outlive(ctx context.Context) context.Context {
	return context.WithValue(context.WithoutCancel(ctx), outlivesKey{}, true)
}

type outlivesKey struct{}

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

// beginNested runs c. The floor's mu is held.
func (r *round) beginNested(c *call) {
	ctx := context.WithValue(c.ctx, callerKey{}, &caller{r, c})
	if ask := r.mayRun(ctx, c); ask != nil { // Lesson 110
		go r.askNested(ctx, c, ask)
		return
	}
	c.started = time.Now()
	r.tell(ToolStarted{Call: c.item, Parent: c.parent.item.CallID})
	go func() { r.finishNested(r.untilStopped(ctx, c)) }()
}

// finishNested gives c's result to the call that made it, and lets the next
// ones start. The history does not get it.
func (r *round) finishNested(d finished) {
	c, f := d.c, r.cfg.Floor
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leaves(c.place)
	if d.refused {
		r.tell(ToolRefused{Call: c.item, Parent: c.parent.item.CallID, Output: d.output.Text, Stopped: d.aborted})
	} else {
		r.tell(ToolDone{Call: c.item, Parent: c.parent.item.CallID, Output: d.output.String(), Parts: d.output.Parts,
			Aborted: d.aborted, Success: d.success})
	}
	c.replied <- d
	r.leftOne(c)
	f.admit()
}

// tell is notify, for whoever holds the floor's mu.
func (r *round) tell(ev Event) {
	if r.cfg.Notify != nil {
		r.cfg.Notify(ev)
	}
}

// leftOne says that c, which the turn waits for, is over.
func (r *round) leftOne(c *call) {
	if c.outlives {
		return
	}
	r.left.Add(-1)
	select {
	case r.nestedDone <- struct{}{}:
	default: // it has been told, and will look
	}
}

// untilStopped is a nested call's result, or that it was stopped as soon
// as its ctx ends: the one that made it waits for this, and the turn for
// that one. A tool that finishes its calls itself is waited for (Lesson
// 49).
//
// Most tools give up as their ctx ends, and return its error. That is no
// word of the tool's, and whether it comes before or after this has looked is
// luck: it reads like one that did not give up. Lesson 72.
func (r *round) untilStopped(ctx context.Context, c *call) finished {
	done := make(chan finished, 1)
	go func() { done <- r.result(ctx, c) }()
	select {
	case f := <-done:
		if ctx.Err() == nil || !f.gaveUp(ctx) {
			return f
		}
	case <-ctx.Done():
		if fin := r.cfg.FinishesOnCancel; fin != nil && fin(c.item.QualifiedName()) {
			return <-done
		}
		select {
		case f := <-done: // it was done, just then
			if !f.gaveUp(ctx) {
				return f
			}
		default:
		}
	}
	took := time.Since(c.started)
	text := abortedAfter(took)
	if why := context.Cause(ctx); !errors.Is(why, context.Canceled) && !errors.Is(why, context.DeadlineExceeded) {
		text = fmt.Sprintf("stopped after %.1fs: %v", took.Seconds(), why) // not the user: the model, say (Lesson 72)
	}
	return finished{c: c, output: codexapi.Result{Text: text}, aborted: true}
}

// gaveUp says whether all that f says is that ctx ended.
func (f finished) gaveUp(ctx context.Context) bool {
	return !f.ok() && strings.TrimPrefix(f.output.Text, "error: ") == ctx.Err().Error()
}

// gate lets calls start in the order they are in: a call that runs alone
// waits until nothing runs, and while it waits or runs, the calls after it
// wait too.
type gate struct {
	calls   []*call // in the order they were asked for
	next    int     // calls[next] is the first that has not started
	running int     // calls started, not finished
	alone   bool    // a call that runs alone is running
}

// admit starts the calls that may start now. start returns false for one
// that is not to run after all.
func (g *gate) admit(start func(*call) bool) {
	for g.next < len(g.calls) {
		c := g.calls[g.next]
		if g.alone || !c.parallel && g.running > 0 {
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
