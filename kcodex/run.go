package kcodex

import (
	"context"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/session"
)

// ErrInterrupted: the turn was stopped before it was over, by Run's ctx or
// by Close.
var ErrInterrupted = errors.New("kcodex: turn interrupted")

// ErrNoTurn: Steer found no Run running.
var ErrNoTurn = errors.New("kcodex: no turn running")

// ErrClosed: the session is over, by Close or by the end of the ctx it
// was started with (session.ErrClosed, the same value).
var ErrClosed = session.ErrClosed

// Result is how a turn ended.
type Result struct {
	TurnID      string // the turn's id, in its session
	LastMessage string // what the model said last: its answer
	Requests    int    // the requests the turn sent, retries included
}

// Run runs one turn: it submits prompt, hands each of the turn's events to
// on (nil: none), and returns once the turn is over, with its result, and
// its error if it failed. on is called in Run's goroutine, in order; the
// turn does not wait for it, so a slow on only makes Run return later.
// On a closed session it returns ErrClosed.
//
// Run reads the session's events itself, up to the turn's last one: the
// event queue has no limit, and events nobody reads would pile up. Only one
// Run reads them at a time: a Run called while another is running waits
// for it, as a second turn would have to anyway.
//
// If ctx ends before the turn is over, Run interrupts the turn and waits
// for it to stop, which the session bounds (100ms for a task that does not
// listen, Lesson 11); then it returns an error that is both
// ErrInterrupted and ctx.Err(), and the session is ready for the next Run.
// Codex's exec does the same on Ctrl+C: it asks for an interrupt, then
// reads on until the turn has stopped.
func (s *Session) Run(ctx context.Context, prompt string, on func(Event)) (Result, error) {
	select {
	case s.reader <- struct{}{}:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	defer func() { <-s.reader }()
	if err := ctx.Err(); err != nil { // the select picks at random when both are ready
		return Result{}, err
	}
	start, err := s.s.StartTurn(ctx, prompt)
	if err != nil {
		return Result{}, err
	}
	if start.NotStarted != "" { // a turn the session runs for no Run: none so far
		return Result{}, fmt.Errorf("kcodex: turn not started: %s", start.NotStarted)
	}
	s.setTurn(start.TurnID)
	defer s.setTurn("")
	defer interruptWhenDone(ctx, s.s)()

	res := Result{TurnID: start.TurnID}
	for {
		// Not ctx: once it ends, the turn's last events are still to come.
		ev, err := s.s.NextEvent(context.Background())
		if err != nil {
			return res, err
		}
		if ev.ID != start.TurnID {
			continue // SessionConfigured, or the answer to some other submission
		}
		switch m := ev.Msg.(type) {
		case session.TurnEvent:
			if on != nil {
				on(m.Event)
			}
		case session.TurnComplete:
			res.LastMessage, res.Requests = m.Result.LastMessage, m.Result.Requests
			return res, m.Err
		case session.TurnAborted:
			if err := ctx.Err(); err != nil {
				return res, fmt.Errorf("%w: %w", ErrInterrupted, err)
			}
			return res, ErrInterrupted
		}
	}
}

// interruptWhenDone submits Interrupt to sess once ctx ends. Call the func
// it returns once the turn is over: if the interrupt is on its way, it
// waits for it to be submitted, so that it lands before anything the next
// Run submits, and stops nothing but this turn. Interrupt names no turn;
// on an idle session it does nothing.
func interruptWhenDone(ctx context.Context, sess *session.Session) (stop func()) {
	submitted := make(chan struct{})
	stopAfter := context.AfterFunc(ctx, func() {
		defer close(submitted)
		_, _ = sess.Submit(context.Background(), session.Interrupt{})
	})
	return func() {
		if !stopAfter() {
			<-submitted
		}
	}
}

// Steer adds text to the turn a Run is running. The turn's next request
// carries it, and the reply on its way is dropped for it at once (instant
// interrupt, Lessons 12 and 14). With no Run running, it returns ErrNoTurn;
// if the turn ends before the text gets to it, an error says so, and the
// text goes nowhere. Codex's steer_turn names the turn the same way.
func (s *Session) Steer(ctx context.Context, text string) error {
	s.mu.Lock()
	id := s.turnID
	s.mu.Unlock()
	if id == "" {
		return ErrNoTurn
	}
	r, err := s.s.Steer(ctx, text, id)
	if err != nil {
		return err
	}
	if r.NotStarted != "" {
		return fmt.Errorf("kcodex: not steered: %s", r.NotStarted)
	}
	return nil
}

func (s *Session) setTurn(id string) {
	s.mu.Lock()
	s.turnID = id
	s.mu.Unlock()
}
