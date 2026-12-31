package session

import (
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 11: a turn can be stopped at any time, alone: the session goes
// on. Interrupt is a submission like any other; the loop stops the turn,
// waits for it to stop, and closes its books with TurnAborted before it
// takes the next submission. It leaves the history good to send: every
// call has its result, and a marker says the user stopped the turn.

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
	if res := a.tidying(); res != nil {
		s.stopTidying(a, *res)
		return
	}
	a.cancel()
	start := time.Now()
	// To make the conversation short is no part of it: stopped, that leaves it
	// as it was, and the scripts of earlier turns run on. Lesson 95. Nor is to hand off.
	apart := a.task.kind().apart()
	var stopped []int
	if !apart {
		stopped = s.stopScripts() // Lesson 72: those of earlier turns, too
	}
	if !a.reported {
		s.waitTurn(a.id, max(interruptGrace-time.Since(start), time.Millisecond))
	}
	a.permit.revoke() // stopped or left behind, it is done with the history and the queue
	// From here on the loop is the only one that writes the history: the
	// one time it does, while it empties the slot.
	for _, call := range unanswered(s.history.ForPrompt()) {
		s.record(codexapi.ToolOutput(call, "aborted"))
	}
	if apart {
		s.keepWhatCame(a.id)
	} else {
		// What a script said and the turn did not get to: the script is stopped,
		// and nobody says it again. Lesson 73.
		s.notices.detach(a.pending)
		s.recordNotices(a.id, s.notices.take())
	}
	// The commands the user typed while it ran stop with it (Lesson 52).
	s.stopBesides(func(b *beside) bool { return b.turn == a.id })
	if reason == Interrupted && !apart { // Codex records the marker for this reason only
		s.record(s.abortedMarker(s.cells.Untold(stopped)))
	}
	// Input steered in that never reached the model goes with the slot,
	// unrecorded (Lesson 12): the user stopped the turn, and what they
	// said to it on the way is likely moot too. Codex drops it as well
	// (clear_pending); its TUI puts it back in the input box.
	s.active = nil
	s.deliver(Event{ID: a.id, Msg: TurnAborted{Reason: reason}})
}

// waitTurn waits up to d for turn id to report, as long as it takes if d
// is 0, and returns the report, if it came. The report of a turn left
// behind before, coming only now, is dropped.
func (s *Session) waitTurn(id string, d time.Duration) (r turnResult, ok bool) {
	var timeout <-chan time.Time // nil: never
	if d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		timeout = t.C
	}
	for {
		select {
		case r := <-s.turnDone:
			if r.id == id {
				return r, true
			}
		case <-timeout:
			return turnResult{}, false
		}
	}
}

// abortedMarker is what the history says of a turn stopped now, scripts
// those stopped with it (fragment.Aborted).
func (s *Session) abortedMarker(scripts []int) codexapi.Item {
	running := slices.ContainsFunc(s.terminals.List(), func(t unifiedexec.Info) bool { return t.Running })
	return fragment.Aborted(running, scripts)
}

// unanswered returns the calls in items that have no output, in order. A
// turn left behind may have recorded a call and not yet its result, when
// its permit was revoked; the API refuses a request with such a call.
// abortTurn answers each with "aborted", as Codex does, though Codex checks
// before every request (ensure_call_outputs_present,
// core/src/context_manager/normalize.rs): kcodex checks once, when a turn
// is stopped, the only time a call can be left without its result.
func unanswered(items []codexapi.Item) []codexapi.Item {
	answered := map[string]bool{}
	for _, it := range items {
		if it.IsToolOutput() {
			answered[it.CallID] = true
		}
	}
	var calls []codexapi.Item
	for _, it := range items {
		if it.IsToolCall() && !answered[it.CallID] {
			calls = append(calls, it)
		}
	}
	return calls
}
