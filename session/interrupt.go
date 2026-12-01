package session

// Lesson 11: a turn can be stopped at any time, alone: the session goes
// on. Interrupt is a submission like any other; the loop stops the turn,
// waits for it to stop, and closes its books with TurnAborted before it
// takes the next submission.

// abortTurn stops the turn running and waits for it to stop; TurnAborted,
// with why, is its last event, and the slot is free again. What the task
// reports is dropped: a turn that was stopped has no result. Codex awaits
// its interrupt in the submission loop the same way (handle_task_abort,
// core/src/tasks/mod.rs).
func (s *Session) abortTurn(reason AbortReason) {
	a := s.active
	a.cancel()
	<-s.turnDone // its report: the task has stopped
	s.active = nil
	s.events.push(Event{ID: a.id, Msg: TurnAborted{Reason: reason}})
}
