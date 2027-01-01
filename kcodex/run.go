package kcodex

import (
	"context"
	"errors"
	"fmt"
	"time"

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
// A script that runs on when its turn is over (CodeModeWait) makes its calls
// while a later one runs: that Run hears of them too, ToolStarted and
// ToolDone, their Parent a call of the turn before. Lesson 72. It is the one that
// has Config.Approve asked about them (Lesson 110).
//
// If ctx ends before the turn is over, Run interrupts the turn and waits
// for it to stop, which the session bounds (100ms for a task that does not
// listen, Lesson 11); then it returns an error that is both
// ErrInterrupted and ctx.Err(), and the session is ready for the next Run.
// Codex's exec does the same on Ctrl+C: it asks for an interrupt, then
// reads on until the turn has stopped.
func (s *Session) Run(ctx context.Context, prompt string, on func(Event)) (Result, error) {
	return s.RunWith(ctx, prompt, SettingsUpdate{}, on)
}

// RunWith is Run with a change of settings, u, made as the turn starts:
// the turn runs with it, and the turns after it too. A change that is
// refused runs no turn: the error is ErrSettings, and the prompt goes
// nowhere. Codex's turn/start takes settings the same way. Lesson 23.
func (s *Session) RunWith(ctx context.Context, prompt string, u SettingsUpdate, on func(Event)) (Result, error) {
	return s.RunInput(ctx, Input{InputText(prompt)}, u, on)
}

// RunInput is RunWith for a prompt with pictures in it. A file that
// cannot be read, or holds no picture, is an error, and no turn runs: the
// prompt goes nowhere. For a model that takes no pictures, the turn runs,
// and a line in the place of each tells the model so (Session.Model says
// what the model takes); the conversation keeps them, and a later turn on
// a model that does has them. Lesson 60.
func (s *Session) RunInput(ctx context.Context, in Input, u SettingsUpdate, on func(Event)) (Result, error) {
	return s.run(ctx, func(ctx context.Context) (session.TurnStart, error) {
		return s.s.StartTurnInput(ctx, in, u)
	}, on)
}

// run runs the turn startTurn starts, as Run says: RunWith's, or
// Recover's (Lesson 40).
func (s *Session) run(ctx context.Context, startTurn func(context.Context) (session.TurnStart, error), on func(Event)) (Result, error) {
	select {
	case s.reader <- struct{}{}:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	defer func() { <-s.reader }()
	if err := ctx.Err(); err != nil { // the select picks at random when both are ready
		return Result{}, err
	}
	// The turn may be under way before StartTurn returns, the model asked,
	// and a Steer may come then: it waits on known for the turn's id.
	known := make(chan struct{})
	s.setTurn("", known)
	defer s.setTurn("", nil)
	start, err := startTurn(ctx)
	if s.afterStartTurn != nil {
		s.afterStartTurn()
	}
	if err == nil && start.NotStarted == "" {
		s.setTurn(start.TurnID, nil)
	}
	close(known)
	if err != nil {
		return Result{}, err
	}
	if start.NotStarted != "" { // a turn the session runs for no Run: none so far
		return Result{}, fmt.Errorf("kcodex: turn not started: %s", start.NotStarted)
	}
	defer interruptWhenDone(ctx, s.s)()
	open := &openCalls{ctx: ctx}
	defer open.close()
	questions := &asking{open, s, s.a.ask}                     // Lesson 61
	hosted := &hosting{open, &s.hosted, s, s.a.runDynamic}     // Lesson 66
	approvals := &approver{open, &s.approving, s, s.a.approve} // Lesson 110
	over := func(k *hostCalls) { k.endAll() }
	defer func() { over(&s.hosted); over(&s.approving) }()

	res := Result{TurnID: start.TurnID}
	for {
		// Not ctx: once it ends, the turn's last events are still to come.
		ev, err := s.s.NextEvent(context.Background())
		if err != nil {
			return res, err
		}
		if low, ok := ev.Msg.(session.LimitLow); ok { // Lesson 90
			// The account's, not a turn's: it has no turn's id to go by. One
			// that waited here for the next Run to come says nothing.
			if s := low.Say(time.Now()); s != "" && on != nil {
				on(Warning{Message: s})
			}
			continue
		}
		if ev.ID == "" && ofIdle(ev.Msg) { // Lesson 105: from before the turn, or while it runs
			if on != nil {
				on(ev.Msg.(session.TurnEvent).Event)
			}
			continue
		}
		if ev.ID != start.TurnID && !ofScript(ev.Msg) {
			continue // SessionConfigured, or the answer to some other submission
		}
		open.report(on)
		switch m := ev.Msg.(type) {
		case session.UserInputRequested: // Lesson 61
			questions.put(ev.ID, m)
		case session.DynamicToolCall: // Lesson 66
			hosted.put(ev.ID, m)
		case session.ApprovalRequested: // Lesson 110
			approvals.put(ev.ID, m)
		case session.TurnEvent:
			switch e := m.Event.(type) {
			case ToolDone:
				open.closed(e.Call.CallID)
				s.hosted.ended(hostKey(ev.ID, e.Call.CallID))
			case ApprovalResolved:
				s.approving.ended(e.ID)
			}
			if on != nil {
				on(m.Event)
			}
		case session.TurnComplete:
			res.LastMessage, res.Requests = m.Result.LastMessage, m.Result.Requests
			over = func(k *hostCalls) { k.turnOver(s.s.Done()) } // Lesson 72: a script may run on
			return res, m.Err
		case session.TurnAborted:
			if err := ctx.Err(); err != nil {
				return res, fmt.Errorf("%w: %w", ErrInterrupted, err)
			}
			return res, ErrInterrupted
		case session.TurnSuspended: // Lesson 40
			return res, ErrSuspended
		}
	}
}

// ofScript says whether m, of another turn than the one running, is a call
// that a script makes which that turn started: it runs on, and what it does
// happens now. Lesson 72. What else such a call says, the change of a file
// (TurnDiff), a plan, is about its own turn, and is not handed on: it would
// pass for this one's.
func ofScript(m session.Msg) bool {
	switch m := m.(type) {
	case session.DynamicToolCall:
		return true
	case session.ApprovalRequested: // Lesson 110
		return true
	case session.TurnEvent:
		switch ev := m.Event.(type) {
		case ToolStarted:
			return ev.Parent != ""
		case ToolDone:
			return ev.Parent != ""
		case ToolRefused:
			return ev.Parent != ""
		case ApprovalResolved:
			return ev.Request.Script != ""
		}
	}
	return false
}

// ofIdle says whether m, of no turn, is of the summary that was written while nobody was there: a
// Run hands it on, though it was no turn's doing. The user has paid for it. Lesson 105. Or it is what
// the server said that it does not read: to a warmup, say, or to a turn, for all that come. Lesson 108.
func ofIdle(m session.Msg) bool {
	if m, ok := m.(session.TurnEvent); ok {
		switch m.Event.(type) {
		case IdleLook, CompactingAhead, AheadReady, AheadDropped, NotRead:
			return true
		}
	}
	return false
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
// interrupt, Lessons 12 and 14). With no Run running, or if the turn ends
// before the text gets to it, it returns ErrNoTurn, and the text went
// nowhere: Run it, if it is worth a turn of its own. Codex's steer_turn
// names the turn the same way.
//
// A Run starting its turn counts as running: the turn may be under way
// before Run knows its id, and Steer waits for the id (or for ctx). Till
// Lesson 20 it said ErrNoTurn then.
func (s *Session) Steer(ctx context.Context, text string) error {
	return s.SteerInput(ctx, Input{InputText(text)})
}

// SteerInput is Steer for input with pictures in it. Lesson 60.
func (s *Session) SteerInput(ctx context.Context, in Input) error {
	s.mu.Lock()
	id, known := s.turnID, s.known
	s.mu.Unlock()
	if known != nil {
		select {
		case <-known:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.mu.Lock()
		id = s.turnID
		s.mu.Unlock()
	}
	if id == "" {
		return ErrNoTurn
	}
	r, err := s.s.SteerInput(ctx, in, id)
	if err != nil {
		return err
	}
	switch r.NotStarted {
	case "":
		return nil
	case session.NoActiveTurn, session.ExpectedTurnMismatch:
		// The turn ended after we looked. For the caller it is as if it
		// had come a moment later: the words are theirs still, to start a
		// turn with. Till Lesson 62 the error was not ErrNoTurn, and an
		// answer that came with the turn's last word had nowhere to go.
		return fmt.Errorf("%w: turn %s ended first", ErrNoTurn, id)
	case session.NotSteerable: // Lesson 95: Run waits for it to be over, and goes on from there
		return fmt.Errorf("%w that takes it: turn %s makes the conversation short", ErrNoTurn, id)
	default:
		return fmt.Errorf("kcodex: not steered: %s", r.NotStarted)
	}
}

// setTurn notes the turn Run is reading, and whether one is starting.
func (s *Session) setTurn(id string, known chan struct{}) {
	s.mu.Lock()
	s.turnID, s.known = id, known
	s.mu.Unlock()
}
