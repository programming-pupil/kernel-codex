package session

import "time"

// Lesson 11: a turn can be stopped at any time, alone: the session goes
// on. Interrupt is a submission like any other; the loop stops the turn,
// waits for it to stop, and closes its books with TurnAborted before it
// takes the next submission.

// interruptGrace is how long abortTurn waits for a turn to stop. Codex
// waits as long (GRACEFULL_INTERRUPTION_TIMEOUT_MS, 100), then aborts the
// task's future: dropped at its next await, it never runs again. Go cannot
// kill a goroutine; kcodex leaves it behind instead.
const interruptGrace = 100 * time.Millisecond

// abortTurn stops the turn running. It cancels the turn's context and
// waits up to interruptGrace for the task to report. A task that has not
// stopped by then is left behind, still running; either way, abortTurn
// revokes its permit, so it can no longer write the history or report,
// and the loop drops its report if it ever comes. TurnAborted, with why,
// is the turn's last event, and the slot is free again; what the task
// reports is dropped, since a turn that was stopped has no result. The
// loop waits, 100ms at most, as Codex's submission loop awaits its
// interrupt (handle_task_abort, core/src/tasks/mod.rs): a submission
// after Interrupt finds the turn over.
func (s *Session) abortTurn(reason AbortReason) {
	a := s.active
	a.cancel()
	s.waitTurn(a.id, interruptGrace)
	a.permit.revoke() // stopped or left behind, it is done with the history and the queue
	s.active = nil
	s.events.push(Event{ID: a.id, Msg: TurnAborted{Reason: reason}})
}

// waitTurn waits up to d for turn id to report. The report of a turn left
// behind before, coming only now, is dropped.
func (s *Session) waitTurn(id string, d time.Duration) {
	timeout := time.NewTimer(d)
	defer timeout.Stop()
	for {
		select {
		case r := <-s.turnDone:
			if r.id == id {
				return
			}
		case <-timeout.C:
			return
		}
	}
}
