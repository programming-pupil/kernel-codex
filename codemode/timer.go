package codemode

import (
	"fmt"
	"math"
	"time"

	"github.com/dop251/goja"
)

// Lesson 72: a script that waits for time to pass, setTimeout, and one that
// wants to be looked at now, yield_control.

// timer is one set with setTimeout. Only the script's goroutine touches it:
// that its time has come is an arrival like the reply of a call, and its
// function runs when the script waits, never in the middle of something.
type timer struct {
	id int
	f  goja.Callable
	t  *time.Timer
}

// setTimeout has f run in ms milliseconds, and returns the timer's id. A
// timer does not keep the script going: when the script is over, what it
// has set never runs. await new Promise(r => setTimeout(r, ms)) waits.
func (r *run) setTimeout(fc goja.FunctionCall) goja.Value {
	if len(r.timers) >= maxTimers {
		panic(r.vm.ToValue(r.error(fmt.Sprintf("setTimeout: a script has %d timers at a time at most", maxTimers), r.here())))
	}
	f, _ := goja.AssertFunction(fc.Argument(0))
	ms := math.Trunc(fc.Argument(1).ToFloat())
	d := longestTimer
	if ms < float64(longestTimer.Milliseconds()) {
		d = time.Duration(max(ms, 0)) * time.Millisecond
	}
	r.lastTimer++
	t := &timer{id: r.lastTimer, f: f}
	r.timers[t.id] = t
	t.t = time.AfterFunc(d, func() { r.arrive(arrival{timer: t}) })
	return r.vm.ToValue(t.id)
}

// clearTimeout takes the timer id back, if it has not run: also one whose
// time has come while the script was busy.
func (r *run) clearTimeout(id goja.Value) {
	if t := r.timers[int(id.ToInteger())]; t != nil {
		t.t.Stop()
		delete(r.timers, t.id)
	}
}

// fire runs t's function, unless t was taken back after its time had come.
// What it throws ends the script, as nobody can catch it.
func (r *run) fire(t *timer) error {
	if r.timers[t.id] != t {
		return nil
	}
	delete(r.timers, t.id)
	_, err := t.f(goja.Undefined())
	return err
}

// stopTimers takes back those still set, when the script is over.
func (r *run) stopTimers() {
	for _, t := range r.timers {
		t.t.Stop()
	}
}

// handOver has whoever waits for the script look at what it has shown, now:
// the one waiting, or, if nobody is, the next who comes to. Taken, however
// that came about, it is over with. It is sent with the lock held, so that
// one never outlives what it was sent for (Take).
//
// In Codex it counts only if somebody waits as it is called.
func (r *run) handOver() {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case r.yield <- struct{}{}:
	default:
	}
}
