package session

import (
	"context"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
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
	policy  models.TruncationPolicy // that turn's model's, for the record
	cancel  context.CancelFunc
}

// besideResult is how a command that ran beside a turn went.
type besideResult struct {
	b *beside
	shellResult
}

// record is what goes into the history, the same as for a command with a
// turn of its own.
func (r besideResult) record() codexapi.Item { return r.item(r.b.command, r.b.policy) }

// runBeside runs t's command beside the turn running, in its working
// directory: ShellStarted now, with the turn's id; the rest once the
// command is over, in besideOver. Its context is the session's, not the
// turn's: the turn's ends when the turn does, interrupted or not, and the
// command is to outlive a turn that ends on its own. abortTurn stops it.
func (s *Session) runBeside(ctx context.Context, id string, t userShellTask) {
	a := s.active
	ctx, cancel := context.WithCancel(ctx)
	b := &beside{id: id, turn: a.id, command: t.command, policy: a.policy, cancel: cancel}
	s.besides = append(s.besides, b)
	s.deliver(Event{ID: b.turn, Msg: ShellStarted{Command: t.command, Submission: id}})
	go func(cwd string, sh usershell.Commands, env shellenv.Env, v saving) {
		r := runShell(ctx, cwd, t, sh, env, s.id, v)
		// The loop takes every result before it stops: abortTurn waits for
		// the turn's commands, closeDown for the rest.
		s.besideDone <- besideResult{b: b, shellResult: r}
	}(a.cwd, a.shell, a.env, a.saving)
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
	if a := s.active; a == nil || !a.pending.put(r.record()) {
		s.settle() // a turn that took its last look: it is over, but for its report
		s.record(r.record())
	}
	s.reportBeside(r)
}

// reportBeside reports ShellDone for a command that ran beside a turn,
// with the turn's id.
func (s *Session) reportBeside(r besideResult) {
	s.deliver(Event{ID: r.b.turn, Msg: r.done(r.b.command, r.b.id)})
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
		s.record(r.record())
		s.reportBeside(r)
	}
}
