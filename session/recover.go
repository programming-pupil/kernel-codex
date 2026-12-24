package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 40: a turn suspended (Suspend) goes on in a session resumed from
// its file (Lesson 39), under its own id: RecoverTurn. Nothing new goes
// into the history: the user's input is in the file already, and the
// model is asked again from where the turn stopped, as the engine asks
// after each tool round. A call left unanswered is answered "aborted",
// as for any resumed session (Lesson 39). The turn's events and lines
// carry its old id: the file says turn 1 started twice, and ended once.
//
// What the turn asked for by itself, not as a setting of the session,
// goes on with it, and with it alone: its access program (Lesson 37),
// which its turn_context line in the file says. The settings are the
// session's, as for any turn. Codex's recover_turn_if_idle
// (core/src/codex_thread.rs): "Recovery starts no new user input and
// preserves the turn ID that was already recorded for the interrupted
// turn"; its RecoverTurnRequest (protocol/src/turn_input.rs) carries the
// "Program recorded in the interrupted turn's persisted context", and it
// does not stick (core/tests/suite/cyber_access_program.rs).

// openTurn is the turn the file of a resumed session left open, and the
// access program it asked for.
type openTurn struct {
	id, program string
}

// ErrNotRecoverable: RecoverTurn named a turn that is not the one the
// file left open, or a turn has run since the session was resumed. A
// turn that went on, or was overtaken by another, must not run again.
var ErrNotRecoverable = errors.New("not the session's open turn")

// RecoverTurn goes on with turn id, the turn the file of a resumed
// session left open (Restored.Open), if no turn is running: it starts
// again under its id, with no new input, asking for the access program
// it asked for. It answers as StartTurn does: TurnID, or NotStarted with
// NotIdle. Any turn started since the resume, or another id, is
// ErrNotRecoverable, and nothing starts. It is submitted under id, and
// takes no new one: the next turn is the one after the last in the file,
// as Codex's recover_turn_if_idle submits under the turn's id.
//
// Only a turn that was suspended is to go on: one the process died in is
// open in the file too, and only the caller knows which (kcodex exec
// keeps a note of each turn it suspends). Codex's recover_turn_if_idle
// trusts its caller for both: it checks neither the id nor the file.
// kcodex checks the file, as Codex's daemon does before it goes on with
// a turn the server stopped (app-server/src/request_processors/
// daemon_continuation.rs).
func (s *Session) RecoverTurn(ctx context.Context, id string) (TurnStart, error) {
	return s.submitInputAs(ctx, id, &turnInput{mode: recovery, turnID: id, task: regularTask{}})
}

// recoverTurn is RecoverTurn, in the loop.
func (s *Session) recoverTurn(ctx context.Context, id string, st *Settings) (TurnStart, error) {
	if s.active != nil {
		return TurnStart{NotStarted: NotIdle, Running: s.active.id}, nil
	}
	o := s.open
	if o == nil || o.id == "" || o.id != id {
		return TurnStart{}, fmt.Errorf("session: turn %s: %w", id, ErrNotRecoverable)
	}
	program := o.program
	return s.startTaskWith(ctx, id, regularTask{}, codexapi.Item{}, st, startOptions{program: &program}), nil
}
