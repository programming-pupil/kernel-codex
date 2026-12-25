package session

import (
	"fmt"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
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
	a.cancel()
	start := time.Now()
	stopped := s.stopScripts() // Lesson 72: those of earlier turns, too
	if !a.reported {
		s.waitTurn(a.id, max(interruptGrace-time.Since(start), time.Millisecond))
	}
	a.permit.revoke() // stopped or left behind, it is done with the history and the queue
	// From here on the loop is the only one that writes the history: the
	// one time it does, while it empties the slot.
	for _, call := range unanswered(s.history.ForPrompt()) {
		s.record(codexapi.ToolOutput(call, "aborted"))
	}
	// What a script said and the turn did not get to: the script is stopped,
	// and nobody says it again. Lesson 73.
	s.notices.detach(a.pending)
	s.recordNotices(a.id, s.notices.take())
	// The commands the user typed while it ran stop with it (Lesson 52).
	s.stopBesides(func(b *beside) bool { return b.turn == a.id })
	if reason == Interrupted { // Codex records the marker for this reason only
		s.record(codexapi.UserMessage(s.abortedMarker(s.cells.Untold(stopped))))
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

// turnAbortedMarker goes into the history once a turn the user stopped is
// over, after all the turn wrote. It is a user message: in the next turn
// the model reads that the user stopped it on purpose, and that what it
// ran may be half done. Codex's format and words (core/src/context/
// turn_aborted.rs), but for one sentence, turnAbortedRunning's.
const turnAbortedMarker = "<turn_aborted>\n" +
	"The user interrupted the previous turn on purpose. " +
	"If any tools/commands were aborted, they may have partially executed.\n" +
	"</turn_aborted>"

// turnAbortedRunning is the marker with Codex's sentence between the two:
// the commands the model started may still run, since stopping a turn
// does not stop them (Lesson 50). Codex always says it; kcodex says it
// only when a command still runs: a model told of commands that are not
// there may go looking for them.
const turnAbortedRunning = "<turn_aborted>\n" +
	"The user interrupted the previous turn on purpose. " +
	"Any running unified exec processes may still be running in the background. " +
	"If any tools/commands were aborted, they may have partially executed.\n" +
	"</turn_aborted>"

// abortedMarker is the marker for a turn stopped now: turnAbortedRunning
// if a command the model started still runs, turnAbortedMarker if not.
// scripts are those that ran on when the user stopped the turn, and were
// stopped with it: the model thinks that they run (Lesson 72). Codex does
// not say that they do not.
func (s *Session) abortedMarker(scripts []int) string {
	marker := turnAbortedMarker
	for _, t := range s.terminals.List() {
		if t.Running {
			marker = turnAbortedRunning
			break
		}
	}
	if len(scripts) > 0 {
		marker = strings.Replace(marker, "If any tools", fmt.Sprintf("Scripts that were running were stopped as well: wait says how far each got (cell IDs: %s). If any tools",
			strings.Trim(strings.ReplaceAll(fmt.Sprint(scripts), " ", ", "), "[]")), 1)
	}
	return marker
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
