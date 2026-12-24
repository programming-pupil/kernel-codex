package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Lesson 61: the engine asks the client. So far events only told: the
// client reads them, and the turn goes on. Some things a turn cannot go on
// without: what the user answers to the model's question here, and in
// later lessons whether a command may run, whether a permission is given,
// what a tool of the host's returned. Each goes the same way:
//
//  1. the turn sends an event that carries an id, and waits;
//  2. the client submits an operation with that id and the answer;
//  3. the loop finds who waits under the id, and hands it over.
//
// A waitlist is what 1 and 3 share: who waits, by id. Codex's TurnState has
// five maps of the kind (core/src/state/turn.rs): pending_approvals,
// pending_request_permissions, pending_user_input, pending_elicitations,
// pending_dynamic_tools, each from an id to a oneshot sender.

// waitlist is the open requests of one kind, by id; A is what answers one.
// The calls of a turn wait on it, the loop answers: they share only this,
// under its lock. It belongs to one turn, so what is asked in one turn can
// never be answered in the next, though a server reuse a call id.
//
// Whatever ends a wait first, an answer, the turn being stopped, the time
// running out, takes the request off the list, and there is one lock to do
// it under. So answer returned nil if, and only if, wait returned that
// answer: a client told its answer was taken can rely on it, and one that
// came too late is told so.
type waitlist[A any] struct {
	mu   sync.Mutex
	open map[string]*waiter[A]
}

type waiter[A any] struct {
	accept func(A) (A, error) // what makes of the answer what is waited for, or refuses it
	done   chan outcome[A]    // room for the one outcome: whoever settles it never waits
}

type outcome[A any] struct {
	answer A
	err    error
}

var (
	// ErrNotWaiting: an answer came to a request that is not open: it
	// was answered before, or given up, or never made.
	ErrNotWaiting = errors.New("session: nothing waits for this answer")
	// errAsked: a request with this id is open already. Codex puts the
	// new one in place of the old, whose caller hears it was cancelled
	// ("Overwriting existing pending user input").
	errAsked = errors.New("session: a request with this id is open already")
)

// wait puts a request on the list under id, tells the client with send,
// and waits: for the answer, which accept has looked at (nil: any will do),
// for dismiss, whose cause is the error, or for ctx to end, whose cause is.
//
// The order matters: on the list first, then sent. The other way round, a
// quick client answers before the request is on the list, hears that
// nothing waits, and the turn waits for an answer that has been given.
func (w *waitlist[A]) wait(ctx context.Context, id string, accept func(A) (A, error), send func()) (A, error) {
	var none A
	if ctx.Err() != nil {
		return none, context.Cause(ctx) // stopped already: do not bother the user
	}
	me := &waiter[A]{accept: accept, done: make(chan outcome[A], 1)}
	w.mu.Lock()
	if w.open[id] != nil {
		w.mu.Unlock()
		return none, fmt.Errorf("%w: %s", errAsked, id)
	}
	if w.open == nil {
		w.open = map[string]*waiter[A]{}
	}
	w.open[id] = me
	w.mu.Unlock()

	send()
	select {
	case o := <-me.done:
		return o.answer, o.err
	case <-ctx.Done():
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case o := <-me.done: // settled before we got the lock: that is how it ended
		return o.answer, o.err
	default:
		delete(w.open, id)
		return none, context.Cause(ctx)
	}
}

// answer hands a to whoever waits under id. An error says why it did not:
// ErrNotWaiting, or what accept said; then the request stays open, and the
// client can answer again. It never waits: the loop calls it.
func (w *waitlist[A]) answer(id string, a A) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	me := w.open[id]
	if me == nil {
		return fmt.Errorf("%w: %s", ErrNotWaiting, id)
	}
	if me.accept != nil {
		var err error
		if a, err = me.accept(a); err != nil {
			return err
		}
	}
	delete(w.open, id)
	me.done <- outcome[A]{answer: a}
	return nil
}

// dismiss gives up every open request: their waits return cause.
func (w *waitlist[A]) dismiss(cause error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, me := range w.open {
		delete(w.open, id)
		me.done <- outcome[A]{err: cause}
	}
}
