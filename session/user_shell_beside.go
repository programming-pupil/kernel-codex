package session

import (
	"context"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 52: a command the user types while a turn runs runs beside it.
// The user need not wait for the model to look at something, nor stop it:
// the turn goes on, and what the command did reaches the model in the
// turn's next request, or the next turn's first.

// beside is a command the user typed, running beside a turn. Codex runs
// one in a task of its own (tokio::spawn), with the turn's context and a
// child of its cancellation token (core/src/session/handlers.rs).
type beside struct {
	id      string // the submission's
	turn    string // the id of the turn it runs beside, its events' id
	command string
	cancel  context.CancelFunc
}

// besideResult is how a command that ran beside a turn exited, as runShell
// says it.
type besideResult struct {
	b        *beside
	exitCode int
	took     time.Duration
	output   string
}

// item is the result's record, a user message, the same as a command with
// a turn of its own records.
func (r besideResult) item() codexapi.Item {
	return codexapi.UserMessage(userShellRecord(r.b.command, r.exitCode, r.took, r.output))
}

// runBeside runs t's command beside the turn running, in its working
// directory: ShellStarted now, with the turn's id; the rest once the
// command is over, in besideOver. Its context is the session's, not the
// turn's: the turn's ends when the turn does, interrupted or not, and the
// command is to outlive a turn that ends on its own. abortTurn stops it.
func (s *Session) runBeside(ctx context.Context, id string, t userShellTask) {
	a := s.active
	ctx, cancel := context.WithCancel(ctx)
	b := &beside{id: id, turn: a.id, command: t.command, cancel: cancel}
	s.besides = append(s.besides, b)
	s.deliver(Event{ID: b.turn, Msg: ShellStarted{Command: t.command, Submission: id}})
	go func(cwd string) {
		code, took, out := runShell(ctx, cwd, t.command, t.timeout)
		if ctx.Err() != nil {
			code, took, out = -1, 0, "command aborted by user"
		}
		// The loop takes every result before it stops: abortTurn waits for
		// the turn's commands, closeDown for the rest.
		s.besideDone <- besideResult{b: b, exitCode: code, took: took, output: out}
	}(a.cwd)
}

// besideOver hands what a command did to the turn running, for its next
// request, then reports ShellDone. If no turn runs, or the one running
// took its last look, the record goes into the history, for the next
// turn; no turn starts for it. The turn that takes it may be one that
// started after the command did. Codex's inject_no_new_turn does the
// same: into the pending input of the turn running, if it is not
// finishing; if it is, once it has finished, into the history
// (core/src/session/inject.rs).
func (s *Session) besideOver(r besideResult) {
	r.b.cancel() // its context: the command is over
	s.besides = slices.DeleteFunc(s.besides, func(b *beside) bool { return b == r.b })
	if a := s.active; a == nil || !a.pending.put(r.item()) {
		s.settle() // a turn that took its last look: it is over, but for its report
		s.record(r.item())
	}
	s.reportBeside(r)
}

// reportBeside reports ShellDone for a command that ran beside a turn,
// with the turn's id.
func (s *Session) reportBeside(r besideResult) {
	s.deliver(Event{ID: r.b.turn, Msg: ShellDone{
		Command: r.b.command, Submission: r.b.id, ExitCode: r.exitCode, Duration: r.took, Output: r.output,
	}})
}

// stopBesides stops the commands running beside a turn that match, and
// waits for them: a command is killed at once, and runShell waits at most
// waitDelay for the pipe. What each did goes into the history, not into a
// turn: the turn they ran beside is over, or being stopped, and drops its
// pending input. A command that does not match but is over meanwhile goes
// there too, for the same reason.
//
// Codex stops them with the turn's token, and records what each did once
// it is over: into the history, the turn gone from the slot by then, at
// no set place among the items the abort records. kcodex waits, and puts
// it before the marker.
func (s *Session) stopBesides(match func(*beside) bool) {
	left := 0
	for _, b := range s.besides {
		if match(b) {
			b.cancel()
			left++
		}
	}
	for left > 0 {
		r := <-s.besideDone
		if match(r.b) {
			left--
		}
		s.besides = slices.DeleteFunc(s.besides, func(b *beside) bool { return b == r.b })
		s.record(r.item())
		s.reportBeside(r)
	}
}
