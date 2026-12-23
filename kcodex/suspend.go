package kcodex

import (
	"context"
	"errors"

	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
)

// ErrSuspended: the turn was suspended (Suspend) before it was over. It
// did not end: the session is over, its file closed, and the turn goes on
// in a session resumed from that file (Recover). Lesson 40.
var ErrSuspended = errors.New("kcodex: turn suspended")

// ErrNotRecoverable: Recover named a turn that is not the one the
// session's file left open, or a turn has run since it was resumed
// (session.ErrNotRecoverable, the same value).
var ErrNotRecoverable = session.ErrNotRecoverable

// Suspend stops the turn a Run (or Recover) is running, without ending
// it, and ends the session: its file says what it said when the turn
// stopped, with no turn_aborted, and is closed, its writer lock let go of,
// by the time Suspend returns. The Run returns ErrSuspended. It returns
// the turn's id, for Recover to go on with it, in a session resumed from
// the file.
//
// With no turn running, or one that was over before it could stop, it
// returns "", and nothing changes. A session that writes no file
// (Config.SessionsDir) has nowhere to go on from: Suspend returns an
// error, and the turn runs on. Close the session all the same. Codex's
// suspend_turn_and_shutdown (core/src/codex_thread.rs).
func (s *Session) Suspend(ctx context.Context) (string, error) {
	out, err := s.s.Suspend(ctx)
	if s.over() {
		s.a.forget(s) // suspended: over, as after Close (Lesson 41)
	}
	if err != nil {
		return "", err
	}
	return out.TurnID, nil
}

// Recover goes on with turn turnID, suspended in the session the file
// this one was resumed from (Agent.Resume) is of: under its id, with no
// new input, the model asked again from where the turn stopped, as it
// would have been asked then. It asks for the access program the turn
// started with, and the next turn for the session's. Otherwise it is
// Run: on gets the turn's events, and it returns once the turn is over.
// Only the turn the file left open goes on, and only as the session's
// first turn: any other is ErrNotRecoverable, and nothing is sent.
// Codex's recover_turn_if_idle.
func (s *Session) Recover(ctx context.Context, turnID string, on func(Event)) (Result, error) {
	return s.run(ctx, func(ctx context.Context) (session.TurnStart, error) {
		return s.s.RecoverTurn(ctx, turnID)
	}, on)
}

// OpenTurn is the turn saved's file leaves open: the last started, which
// neither ended nor was stopped; "" if none. A turn suspended is open,
// and so is one the process died in. Lesson 40.
func OpenTurn(saved *rollout.Saved) string {
	return session.Restore(saved).Open()
}
