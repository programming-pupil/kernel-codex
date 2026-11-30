package session

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
)

// SubmissionCapacity is how many submissions can wait in the queue. When
// it is full, the next submitter waits: the queue pushes back on whoever
// sends too fast. Codex's is 512 too (SUBMISSION_CHANNEL_CAPACITY).
const SubmissionCapacity = 512

// Config is what a session needs.
type Config struct {
	// Engine is how each turn runs. Its Notify is not used: what the
	// engine reports goes to the event queue.
	Engine engine.Config
	// Instructions, if not "", is a developer message recorded once,
	// before the first turn.
	Instructions string
}

// Session is a conversation run by a goroutine of its own, the loop. A
// client talks to it only through the two queues: it submits, and it
// reads events. Codex's Session runs submission_loop the same way; a
// CodexThread is what a client holds.
type Session struct {
	cfg Config
	ids atomic.Int64 // the last submission id handed out

	sq       chan submission // the submission queue
	events   *eventQueue     // the event queue
	turnDone chan turnResult // a turn's goroutine reports back to the loop
	done     chan struct{}   // closed when the loop has stopped

	// Only the loop touches these, and the goroutine of the one turn
	// running touches the history; no lock is needed.
	active  *activeTurn
	history history.History
}

// Op is an operation a client submits, other than user input: a control
// operation. Codex's Op has 35 kinds; lesson 9 needs one, Shutdown.
type Op interface{ isOp() }

// Shutdown ends the session: it stops the turn running, if any, sends
// ShutdownComplete, the last event, and closes the event queue. Codex's
// Op::Shutdown does the same, ShutdownComplete included.
type Shutdown struct{}

func (Shutdown) isOp() {}

// submission is one entry of the submission queue: an id, and either a
// control operation or user input. Codex's Submission is the same: its op
// (SubmissionOp) is an Op, or TurnInput, which only core can build.
type submission struct {
	id   string
	op   Op         // a control operation, or
	turn *turnInput // user input
}

// turnInput is user input on its way to the loop. It waits for an answer
// on reply: Codex's SubmissionOp::TurnInput carries a reply channel the
// same way.
type turnInput struct {
	text  string
	reply chan TurnStart // room for the one answer: the loop never waits on it
}

// TurnStart is what the session did with user input. Exactly one of the
// two is set. Codex answers with TurnInputSubmission (Started, Steered,
// NotSubmitted, ...).
type TurnStart struct {
	TurnID     string // the turn it started; its events carry this id
	NotStarted Reason // why it started none
}

// Reason says why user input started no turn.
type Reason string

// NotIdle: a turn is running, and this one waits for no one. Codex's
// start_turn_if_idle answers NotSubmitted { reason: NotIdle }; steering
// the input into the running turn comes with a later lesson.
const NotIdle Reason = "not idle"

type activeTurn struct {
	id     string
	cancel context.CancelFunc
}

type turnResult struct {
	id  string
	res engine.Result
	err error
}

// Start starts a session and its loop, and returns at once. The first
// event is SessionConfigured. The session lasts until ctx ends.
func Start(ctx context.Context, cfg Config) *Session {
	s := &Session{
		cfg:      cfg,
		sq:       make(chan submission, SubmissionCapacity),
		events:   newEventQueue(),
		turnDone: make(chan turnResult, 1),
		done:     make(chan struct{}),
	}
	if cfg.Instructions != "" {
		s.history.Record(codexapi.DeveloperMessage(cfg.Instructions))
	}
	var tools []string
	for _, t := range cfg.Engine.Tools {
		tools = append(tools, t.Name)
	}
	s.events.push(Event{Msg: SessionConfigured{Model: cfg.Engine.ModelName, Tools: tools}})
	go s.loop(ctx)
	return s
}

// StartTurn submits user input and waits for the loop's answer: the turn
// it started, or why it started none. It does not wait for the turn: the
// turn's events come on the event queue, with TurnStart.TurnID as their
// ID. Codex's start_turn_if_idle waits only for the routing decision too.
func (s *Session) StartTurn(ctx context.Context, text string) (TurnStart, error) {
	in := &turnInput{text: text, reply: make(chan TurnStart, 1)}
	if err := s.send(ctx, submission{id: s.nextID(), turn: in}); err != nil {
		return TurnStart{}, err
	}
	// The loop answers at once; it never waits on anything while it
	// decides. Codex's caller waits the same way, without a timeout.
	select {
	case r := <-in.reply:
		return r, nil
	case <-s.done:
		select {
		case r := <-in.reply: // it answered, then stopped
			return r, nil
		default: // it stopped before getting to it
			return TurnStart{}, ErrClosed
		}
	}
}

// Submit puts a control operation in the submission queue and returns its
// id, without waiting for it to be handled: the events that answer it
// carry that id. Once the session is over it returns ErrClosed. Codex's
// submit does the same, InternalAgentDied for ErrClosed.
func (s *Session) Submit(ctx context.Context, op Op) (string, error) {
	id := s.nextID()
	return id, s.send(ctx, submission{id: id, op: op})
}

// ShutdownAndWait submits Shutdown and waits for the loop to stop. A
// session that is over already is fine. Codex has one by the same name.
func (s *Session) ShutdownAndWait(ctx context.Context) error {
	if _, err := s.Submit(ctx, Shutdown{}); err != nil && !errors.Is(err, ErrClosed) {
		return err
	}
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// NextEvent returns the next event, waiting for one. After the last event
// of a session that has stopped, it returns ErrClosed.
func (s *Session) NextEvent(ctx context.Context) (Event, error) {
	return s.events.pop(ctx)
}

// nextID hands out submission ids: "1", "2", ... Codex uses UUIDv7s,
// unique across sessions and ordered by time.
func (s *Session) nextID() string {
	return strconv.FormatInt(s.ids.Add(1), 10)
}

// send puts a submission in the queue, waiting while the queue is full.
// The queue is never closed: a send on a closed channel would panic, and a
// client may send at any time. done says the loop has stopped instead.
// Codex's channel closes on its own, when the last sender is dropped; a
// send after that is an error, not a panic.
func (s *Session) send(ctx context.Context, sub submission) error {
	select {
	case <-s.done:
		return ErrClosed
	default:
	}
	select {
	case s.sq <- sub:
		return nil
	case <-s.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// loop is the session's own goroutine. It takes the submissions in the
// order they came and hands each to its handler; it hears when a turn is
// over. It never runs a turn itself: a turn may take minutes, and the
// loop must stay free to take the next submission. Codex's
// submission_loop: a select over the queue and a few signals, then a
// match on the op.
func (s *Session) loop(ctx context.Context) {
	defer close(s.done)
	for {
		select {
		case sub := <-s.sq:
			if exit := s.handle(ctx, sub); exit {
				return
			}
		case r := <-s.turnDone:
			s.finishTurn(r)
		case <-ctx.Done():
			// Like Shutdown, with no submission to answer. Codex's loop
			// tears down the same way when its channel closes.
			s.shutdown("")
			return
		}
	}
}

// handle hands a submission to its handler, and says whether the loop is
// to stop.
func (s *Session) handle(ctx context.Context, sub submission) (exit bool) {
	if in := sub.turn; in != nil {
		in.reply <- s.startTurn(ctx, sub.id, in.text)
		return false
	}
	switch sub.op.(type) {
	case Shutdown:
		s.shutdown(sub.id)
		return true
	}
	return false
}

// startTurn starts a turn if none is running, in a goroutine of its own,
// and says which. Codex's turn handler spawns a task the same way
// (spawn_task).
func (s *Session) startTurn(ctx context.Context, id, text string) TurnStart {
	if s.active != nil {
		return TurnStart{NotStarted: NotIdle}
	}
	turnCtx, cancel := context.WithCancel(ctx)
	s.active = &activeTurn{id: id, cancel: cancel}
	s.events.push(Event{ID: id, Msg: TurnStarted{}})
	go s.runTurn(turnCtx, id, text)
	return TurnStart{TurnID: id}
}

// runTurn is a turn's goroutine. The engine's events go to the queue, with
// the turn's id; when it is over, it reports back to the loop.
func (s *Session) runTurn(ctx context.Context, id, text string) {
	cfg := s.cfg.Engine
	cfg.Notify = func(ev engine.Event) {
		s.events.push(Event{ID: id, Msg: TurnEvent{ev}})
	}
	res, err := engine.RunTurn(ctx, cfg, &s.history, text)
	s.turnDone <- turnResult{id: id, res: res, err: err}
}

// finishTurn closes the books on a turn: TurnComplete is its last event.
func (s *Session) finishTurn(r turnResult) {
	s.active.cancel()
	s.active = nil
	s.events.push(Event{ID: r.id, Msg: TurnComplete{Result: r.res, Err: r.err}})
}

// shutdown ends the session: it stops the turn running, if any, and waits
// for it; ShutdownComplete, with the id of the Shutdown, is the last
// event, and the event queue is closed.
func (s *Session) shutdown(id string) {
	if s.active != nil {
		s.active.cancel()
		s.finishTurn(<-s.turnDone)
	}
	s.events.push(Event{ID: id, Msg: ShutdownComplete{}})
	s.events.close()
}
