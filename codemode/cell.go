package codemode

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/dop251/goja"
)

// Lesson 72: a script that takes long. Whoever started it need not wait for
// its end: they look in after a while, take what it has shown so far, and
// leave it running.

// Cell is a script under way, or over. Codex's word for it, as in a
// notebook.
type Cell struct {
	r    *run
	stop context.CancelCauseFunc
	over chan struct{} // closed once the script and its calls are over
	gone chan struct{} // closed once the script's goroutine has ended
}

// Start starts s, and returns at once. It runs until it is over, one of its
// limits is reached, ctx ends, or Stop.
func Start(ctx context.Context, s Script) *Cell {
	ctx, stop := context.WithCancelCause(ctx)
	r := &run{ctx: ctx, vm: goja.New(), last: lastLine(s.Source), tools: s.Tools, limits: s.Limits.orDefault(),
		arrived: make(chan struct{}, 1), yield: make(chan bool, 1), stuck: make(chan struct{}), timers: map[int]*timer{}, kept: cmp.Or(s.Store, &Store{}),
		tell: s.Notify, looked: true} // whoever starts it looks first
	r.shown.limit = r.limits.Shown
	r.watch = &watch{limits: r.limits, stop: r.stop}
	c := &Cell{r: r, stop: stop, over: make(chan struct{}), gone: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		defer close(c.gone)
		defer func() {
			if v := recover(); v != nil { // the engine's own fault, not the end of kcodex
				done <- fmt.Errorf("the script engine panicked: %v", v)
			}
		}()
		done <- r.script(s.Source)
	}()
	go func() {
		defer stop(nil) // nothing of it needs ctx any more
		defer close(c.over)
		r.end(r.outcome(done))
	}()
	return c
}

// outcome waits for the script to be over, or to have to be left behind,
// and says why it did not get to its end.
func (r *run) outcome(done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-r.ctx.Done():
		select {
		case err := <-done: // it was over, just then
			return err
		default:
			err := context.Cause(r.ctx)
			r.vm.Interrupt(err)
			return err
		}
	case <-r.stuck:
		return r.why
	}
}

// Stop ends the script, and the calls it has made, for reason: that is the
// Outcome's Err then. It does not wait: Over does. One that is over stays
// as it is.
func (c *Cell) Stop(reason error) { c.stop(reason) }

// Over is closed once the script is over, and its calls are.
func (c *Cell) Over() <-chan struct{} { return c.over }

// Gone is closed once nothing of the script is left: after Over, for one
// that could not be stopped (Run). Until then it takes up a processor.
func (c *Cell) Gone() <-chan struct{} { return c.gone }

// Wait waits until the script is over, d has passed, something comes on
// wake, ctx ends, or the script asks to be looked at (yield_control(),
// notify()); whichever is first. wake may be nil. Take must follow: until
// then, what the script says with notify() waits for it.
//
// It does not say which it was, for that says nothing: a script may be over
// just as the time is up, and Go takes either. Ask Take, which looks.
func (c *Cell) Wait(ctx context.Context, d time.Duration, wake <-chan struct{}) {
	c.r.mu.Lock()
	c.r.looked = true
	c.r.mu.Unlock()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-c.over:
	case said := <-c.r.yield:
		if said {
			c.lastWord(ctx)
		}
	case <-t.C:
	case <-wake:
	case <-ctx.Done():
	}
}

// lastWord waits a moment for a script that has just said something to be
// over: many say "done" in their last line. Told that it runs on, the model
// asks again, for a request, only to hear that it is over. Lesson 73.
func (c *Cell) lastWord(ctx context.Context) {
	t := time.NewTimer(moment)
	defer t.Stop()
	select {
	case <-c.over:
	case <-t.C:
	case <-ctx.Done():
	}
}

// Take is what came of the script since it was last asked: what it has
// shown and stored since, and all the calls it has made. over says that this
// is the end, and Err, Unseen and Missed are set; else it goes on, and there
// is more to come.
//
// This is where it is settled which came first, the end of the script or
// whoever stopped waiting for it: the two take one lock. So the end is told
// once, whole, and nothing that was shown is told twice, or lost.
func (c *Cell) Take() (out Outcome, over bool) {
	r := c.r
	r.mu.Lock()
	defer r.mu.Unlock()
	out.Shown, out.Omitted, out.Unkept = r.shown.take()
	out.Stored, out.Missed = r.keeps()
	out.Quiet, r.quiet = r.quiet, 0
	r.looked = false // and whoever wants more, waits
	select {
	case <-r.yield: // whatever it was to be looked at for, is in out
	default:
	}
	for _, k := range r.calls {
		out.Calls = append(out.Calls, k.called(r.final))
	}
	if r.final {
		out.Err, out.Unseen = r.out.Err, r.out.Unseen
	}
	return out, r.final
}
