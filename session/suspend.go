package session

import (
	"context"
	"errors"
	"fmt"
)

// Lesson 40: the process is about to exit, and a turn is running: the
// machine shuts down, the container is stopped, the job is cancelled. Who
// stops it sends SIGTERM, and waits a few seconds before SIGKILL; a turn
// can run for minutes. Stopping it as an interrupt would close its books
// (TurnAborted, Lesson 11): the turn would be over, the model told the
// user stopped it on purpose, which no user did. Killed instead, it is a
// turn the file leaves open (Lesson 39), which nothing goes on with.
//
// Suspend is the third way: the turn stops, its books left open. The file
// says what it says of a turn the process died in, no TurnAborted, no
// "aborted" output, no marker; the session closes its file and ends. The
// caller keeps the turn's id, and a session resumed from the file later
// goes on with the turn, under its own id (RecoverTurn). Codex's
// suspend_turn_and_shutdown (core/src/session/turn_suspension.rs): "A
// suspended task emits no terminal outcome."

// SuspendOutcome is what Suspend did: TurnID or NotSuspended is set,
// never both. Codex's SuspendTurnOutcome: Suspended { turn_id }, NotActive,
// UnsupportedTask.
type SuspendOutcome struct {
	TurnID       string // the turn suspended; the session is over
	NotSuspended Reason // why none was; the session goes on
}

// Why Suspend suspended no turn.
const (
	// NotActive: no turn was running, or the one running was over by the
	// time Suspend got to it, and ended as usual.
	NotActive Reason = "not active"
	// UnsupportedTask: the turn running is not a regular one: a user
	// shell command, say. Only a regular turn can go on later.
	UnsupportedTask Reason = "unsupported task"
)

// ErrNoRollout: the session writes no file (Config.Rollout): a turn
// suspended could go on from nowhere. The turn goes on running. Codex
// refuses the same way ("suspend an unfinished root turn" needs a live
// thread to persist to).
var ErrNoRollout = errors.New("session: no file to suspend the turn into")

// suspendOp is Suspend on the submission queue; reply has room for the
// one answer. Codex's Op::SuspendTurnAndShutdown carries its reply the
// same way.
type suspendOp struct {
	reply chan suspendAnswer
}

func (suspendOp) isOp() {}

type suspendAnswer struct {
	out SuspendOutcome
	err error
}

// Suspend stops the regular turn running without closing its books, and
// ends the session; it returns once the session's file is closed, its
// writer lock let go: a process that resumes the session may start at
// once. The turn's last event is TurnSuspended, ShutdownComplete the
// session's.
//
// With no turn to suspend (NotSuspended), nothing changes: the session
// goes on, and the caller decides what next. On an error, the turn goes on
// running if the file could not take what waited (ErrNoRollout, a write
// that failed); if the file could not be closed, the turn is stopped, the
// session over, and the file may lack its last lines: then no one should
// go on from it as if the turn had been suspended. Codex reports success
// only once "history is durable and its writer has closed".
func (s *Session) Suspend(ctx context.Context) (SuspendOutcome, error) {
	reply := make(chan suspendAnswer, 1)
	if err := s.send(ctx, submission{id: s.nextID(), op: suspendOp{reply: reply}}); err != nil {
		return SuspendOutcome{}, err
	}
	a, err := answer(s, reply)
	if err != nil {
		return SuspendOutcome{}, err
	}
	return a.out, a.err
}

// suspend is Suspend, in the loop; id is the submission's. It says whether
// the loop is to stop: once the turn is suspended, the session is over. Codex's order, but for one step kcodex needs not:
//
//  1. Write what waits, while the turn still runs: if that fails, the
//     turn goes on, and nothing is lost. Codex: "Flush before canceling
//     execution so a persistence failure leaves the original turn
//     running."
//  2. Stop the turn, as an interrupt does: cancel, 100ms to stop, then
//     left behind (Lesson 11). A turn that reports it was done meanwhile
//     is over, not suspended: its books close as usual.
//  3. Its input, if the turn never wrote it, goes into the file: a turn
//     goes on from the file, and must find there what the user said.
//     Input steered in on the way is dropped, as an interrupt drops it.
//     Codex: record_pending_initial_input, then clear_pending. But where
//     the turn had given its answer, what was steered in is all it goes
//     on for: that goes into the file, too, or whoever goes on would find
//     nothing to do. Such a turn made the conversation short for the next
//     meanwhile, say (Lesson 96); with nothing steered in, it is over, not
//     suspended.
//  4. Close the file, which lets go of the writer lock, and only then
//     answer: whoever goes on with the turn writes the file alone.
//     Codex: "Announce completion only after extension cleanup and writer
//     closure so a replacement worker cannot write the same thread
//     concurrently."
//
// The step kcodex needs not is Codex's fence (turn_starts_closed: no turn
// starts while a suspension is under way, NotSubmittedReason::
// ServerDraining): the loop does all of this in one go and then stops, so
// a StartTurn behind it in the queue is never taken, and its caller gets
// ErrClosed.
func (s *Session) suspend(id string) (SuspendOutcome, bool, error) {
	s.settle() // a turn that took its last look is over: it ends as usual
	a := s.active
	switch {
	case a == nil:
		return SuspendOutcome{NotSuspended: NotActive}, false, nil
	case a.task.kind() != kindRegular:
		return SuspendOutcome{NotSuspended: UnsupportedTask}, false, nil
	case s.rec == nil:
		return SuspendOutcome{}, false, ErrNoRollout
	}
	if err := s.rec.Flush(); err != nil {
		return SuspendOutcome{}, false, fmt.Errorf("session: write before suspending: %w", err)
	}
	if done := a.tidying(); done != nil { // over, but for what is for the next turn (Lesson 96)
		s.stopTidying(a, *done)
		return SuspendOutcome{NotSuspended: NotActive}, false, nil
	}
	a.cancel()
	r, ok := s.waitTurn(a.id, interruptGrace)
	if ok && r.err == nil { // done before it heard: nothing to go on with
		s.finishTurn(r)
		return SuspendOutcome{NotSuspended: NotActive}, false, nil
	}
	// Steered in, never sent: dropped, unless the turn goes on for that alone. It may
	// have been left behind before it could look (finish). What a script said is kept
	// for closeDown.
	only := a.pending.goesOnForThis() || a.answered.Load() != nil
	came := s.notices.detach(a.pending)
	a.permit.revoke()    // stopped or left behind, it writes nothing more
	if !a.permit.wrote { // Lesson 82: what the program brought as well; that it was cut, nobody is there to hear
		for _, it := range a.input.after(s.history.ForPrompt(), s.cfg.Load().UntrustedAsMessages, func(string) {}) {
			s.record(it)
		}
	}
	if only {
		for _, it := range came {
			s.record(it)
		}
	}
	s.active = nil
	s.deliver(Event{ID: a.id, Msg: TurnSuspended{}})
	err := s.closeDown(id)
	if err != nil {
		return SuspendOutcome{}, true, fmt.Errorf("session: close the file of the suspended turn: %w", err)
	}
	return SuspendOutcome{TurnID: a.id}, true, nil
}
