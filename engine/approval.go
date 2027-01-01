package engine

import (
	"context"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 110: before a call runs, somebody may have to agree to it. There is
// one place for that, here, and every call comes through it: the model's own,
// and those its scripts make. A call is asked about when it is its turn to run,
// not when it comes in: the one before it may have rewritten the file that this
// one runs. It keeps its place on the Floor meanwhile, and what comes after it
// waits, as it would wait for the call itself. Codex asks at the same point,
// inside the tool's lock (core/src/tools/orchestrator.rs).
//
// ToolStarted means from now on that the call runs, and no more that it is
// about to. One that is not agreed to has none, and no ToolDone: it has a
// ToolRefused.

// ToolRefused: a call did not run, and will not: it was asked for, and not
// agreed to. Output is what the model reads instead of a result; it is recorded
// as ToolDone's is. No ToolStarted comes before it.
type ToolRefused struct {
	Call   codexapi.Item
	Parent string // the call that made it, a script; "": the model
	Output string
	// Stopped: the turn was stopped while it was asked about.
	Stopped bool
}

func (ToolRefused) isEvent() {}

// ApprovalResolved: it was decided whether a call runs, and By says by whom. It
// comes from whoever asks (Config.Approve), before the call's ToolStarted or
// ToolRefused. ID is the question's, if there was one: nobody is asked about what
// they agreed to before, or if nobody is there.
type ApprovalResolved struct {
	ID      string
	CallID  string
	Request approval.Request
	approval.Answer
}

func (ApprovalResolved) isEvent() {}

// asked is what came of asking about c.
type asked struct {
	c      *call
	ok     bool
	refuse string // if not ok
}

// question asks somebody whether a call may run, and waits.
type question func(context.Context) (ok bool, refuse string)

// mayRun is what asks about c; nil: nobody need be asked. It is called where c
// would start.
//
// What was agreed to is what runs: a file may have changed while somebody
// thought about it, so once they say yes it is looked at again, and if it is
// another call by now, that one is asked about.
func (r *round) mayRun(ctx context.Context, c *call) question {
	if r.cfg.Approve == nil || c.item.Status == "incomplete" { // that one will not run (cutOff)
		return nil
	}
	req := r.request(ctx, c)
	c.let = req
	ask := r.asks(ctx, c, req)
	if ask == nil {
		return nil
	}
	return func(ctx context.Context) (bool, string) {
		for {
			if ok, refuse := ask(ctx); !ok {
				return false, refuse
			}
			now := r.request(ctx, c)
			c.let = now
			if now.Is(req) {
				return true, ""
			}
			req = now.Since(req)
			if ask = r.asks(ctx, c, req); ask == nil {
				return true, ""
			}
		}
	}
}

func (r *round) request(ctx context.Context, c *call) approval.Request {
	req := approval.Request{Tool: c.item.QualifiedName(), Text: c.item.CallInput()}
	if r.cfg.Approval != nil {
		req = r.cfg.Approval(ctx, c.item)
	}
	if c.parent != nil {
		req.Script = c.parent.item.CallID
	}
	return req
}

func (r *round) asks(ctx context.Context, c *call, req approval.Request) question {
	if req.Need == approval.Free && req.Kind == approval.Tool {
		return nil
	}
	return r.cfg.Approve(ctx, c.item, req) // Lesson 111: of a command that only looks it makes a note
}

// ask asks about c, in a goroutine of its own, and hands in the answer.
func (r *round) ask(ctx context.Context, c *call, ask question) {
	ok, refuse := ask(ctx)
	select {
	case r.asked <- asked{c, ok, refuse}:
	case <-r.stop:
	}
}

// decided takes in what came of asking about a call: it runs, or it never will.
// If the turn was stopped meanwhile, it does not, and none comes after it.
func (r *round) decided(ctx context.Context, a asked) {
	if ctx.Err() != nil {
		r.stopped(a)
		return
	}
	a.c.asking = false
	if a.ok {
		r.run1(a.c)
		return
	}
	r.refused(a, false)
	r.leave(a.c)
	r.flush()
	if a.c.place != nil {
		r.cfg.Floor.leave(a.c.place)
	}
	r.admit(r.start)
}

// stopped takes in what came of asking about a call of a turn that is stopped: it
// does not run, though somebody may just have agreed to it.
func (r *round) stopped(a asked) {
	a.c.asking = false
	if a.ok {
		a.refuse = abortedBeforeDispatch
	}
	r.refused(a, true)
}

// refused has what the model is to read of a call that will not run in the
// place of its result.
func (r *round) refused(a asked, stopped bool) {
	a.c.done, a.c.output = true, codexapi.Result{Text: a.refuse}
	r.cfg.notify(ToolRefused{Call: a.c.item, Output: a.refuse, Stopped: stopped})
}

// run1 runs c, which nothing stands in the way of any more.
func (r *round) run1(c *call) {
	c.started = time.Now()
	r.cfg.notify(ToolStarted{Call: c.item})
	go r.run(c)
}

// askNested asks about a call that a script makes, and runs it, or has the
// script hear that it did not. The script's call waits here, not the script's
// clock (Lesson 72: tools.Cells).
func (r *round) askNested(ctx context.Context, c *call, ask question) {
	ok, refuse := ask(ctx)
	f := r.cfg.Floor
	if ok && ctx.Err() == nil {
		f.mu.Lock()
		c.started = time.Now()
		r.tell(ToolStarted{Call: c.item, Parent: c.parent.item.CallID})
		f.mu.Unlock()
		r.finishNested(r.untilStopped(ctx, c))
		return
	}
	if ok { // agreed to as the script was stopped
		refuse = abortedBeforeDispatch
	}
	no := false
	r.finishNested(finished{c: c, output: codexapi.Result{Text: refuse}, success: &no, refused: true, aborted: ctx.Err() != nil})
}
