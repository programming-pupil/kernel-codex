package session

import (
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 11: a turn that does not stop in time is left behind, still
// running: Go cannot kill a goroutine. What it could harm, the history and
// the event queue, it holds only through a permit, which the loop takes
// back before it lets go of the turn.

// permit is what a turn's task writes the history and reports with; each
// turn gets its own. Once revoked, it does nothing: a task left behind can
// no longer write the history, read it, or report.
type permit struct {
	mu      sync.Mutex
	revoked bool
	// wrote says the task has recorded something in the history: a
	// regular task records its input first. Read it once the permit is
	// revoked (Lesson 40).
	wrote bool
	// before, if not nil, is called each time before the permit is asked for: a test
	// stops the turn there, and has it left behind (Session.beforePermit). Lesson 99.
	before func()
}

// do runs f, unless the permit is revoked. f runs with the permit held,
// so revoke waits for it.
func (p *permit) do(f func()) {
	if p.before != nil {
		p.before()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revoked {
		return // taken back: f does not run
	}
	f()
}

// revoke takes the permit back. It waits for the f running, if any: once
// it returns, nothing done with the permit gets through.
func (p *permit) revoke() {
	p.mu.Lock()
	p.revoked = true
	p.mu.Unlock()
}

// turnHistory is the session's history as a turn sees it: every write and
// every read goes through the turn's permit.
type turnHistory struct {
	h   *history.History
	p   *permit
	rec threadstore.Thread // the session's, if any: every item goes to its file too (Lesson 38)
	// images is how big the pictures recorded may be (pictureBudget).
	// Lesson 59.
	images images.Budget
	// policy is how much of what a tool returned is recorded (throughGate).
	// Lesson 91.
	policy excerpt.Limit
	// cut is told of each result the model gets a part of, once it is
	// recorded. Lesson 91.
	cut func(engine.OutputCut)
	// saving is where all of such a result goes. Lesson 92.
	saving saving
	// fitted is how much of the result of a call there is room for; nil: policy goes for all.
	// Lesson 106.
	fitted *fitting
	// sealed is told, with the permit, that a part of a reply is for the server only: what it
	// made, unasked, of what was said before. Lesson 103.
	sealed func()
}

// Record records items, unless the permit is revoked: the pictures in
// them as they can be sent (readyImages), what tools returned no longer than
// the model reads (throughGate). That is done before the permit is asked for:
// whoever takes it back must not wait for it.
func (t turnHistory) Record(items ...codexapi.Item) {
	items, cuts := t.gate(readyImages(items, t.images))
	t.p.do(func() {
		recordItems(t.h, t.rec, items...)
		if t.sealed != nil && sealedIn(items) {
			t.sealed()
		}
		t.p.wrote = true
	})
	for _, c := range cuts {
		t.cut(c)
	}
}

// gate is items with the results of tools as the history gets them (throughGate), those that are
// cut saved whole before.
func (t turnHistory) gate(items []codexapi.Item) (out []codexapi.Item, cuts []engine.OutputCut) {
	if t.fitted == nil {
		return throughGate(t.saving.save(items, t.policy), t.policy)
	}
	for i := range items { // each has a limit of its own
		p := t.fitted.of(items[i].CallID)
		one, cut := throughGate(t.saving.save(items[i:i+1], p), p)
		out, cuts = append(out, one...), append(cuts, cut...)
	}
	return out, t.fitted.cutsOf(cuts)
}

// ForPrompt returns every item; nil once the permit is revoked. A turn
// left behind reading the history while the next turn writes it would be
// a data race too.
//
// So whoever has counted how many of them are what reads them once, and looks
// before it cuts them by that: if the turn's context goes on after they were read,
// they were all there, for the context ends before the permit is revoked. To look
// first does not help: the permit may go in between. Lesson 99.
func (t turnHistory) ForPrompt() []codexapi.Item {
	var items []codexapi.Item
	t.p.do(func() { items = t.h.ForPrompt() })
	return items
}
