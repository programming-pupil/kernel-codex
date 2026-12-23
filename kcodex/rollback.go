package kcodex

import (
	"context"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 46: a session rolled back, its last turns dropped. Codex's
// thread/revert, which the TUI sends as Esc Esc picks a turn to edit.

// RollbackParams say which turns Rollback drops: the last Turns, or turn
// Before and every one after it. One of the two.
type RollbackParams struct {
	Turns  int
	Before string
}

// Rollback drops the turns p says from session id's history, kept in the
// Agent's store (threadstore's Rollback), and opens the session again to
// go on from what is left: its next request starts as the one the first
// turn dropped sent did, all but the user's words, and the server's cache
// of it serves.
//
// What it would drop is checked first, from the history kept: turns it
// does not have are refused (threadstore.ErrTooFewTurns, ErrNoTurn, ...),
// and the session is left as it is, open or not.
//
// If the session is open on the Agent, it is closed first, a turn
// running stopped (Close), and opened again with the settings it had,
// and the effort its requests pinned (Lesson 24), as Fork does: Codex's
// thread/revert does the same, shutting the thread down and resuming it
// with the settings it had. Else it is opened as ResumeID opens it, with
// the Agent's settings. If the store refuses the rollback once the
// session is closed (threadstore.ErrChanged, say), an open session is
// opened again all the same, as it was: Rollback returns it, with the
// error. Codex reloads the thread too, and then reports the error.
//
// What the dropped turns' tools did, to the files of the folder say,
// stays done: Codex's "It does not revert local file changes."
//
// With no session id in the store, Rollback returns ErrNoSession; without
// a store, an error. If the session is opened again by someone else
// while it is being rolled back, an error: it is not rolled back then.
func (a *Agent) Rollback(ctx context.Context, id string, p RollbackParams) (*Session, error) {
	if a.store == nil {
		return nil, errNoStore("Rollback")
	}
	if !ids.Valid(id) {
		return nil, fmt.Errorf("kcodex: Rollback: %q is no session id", id)
	}
	tp := threadstore.RollbackParams{ID: id, Turns: p.Turns, Before: p.Before}
	saved, err := a.store.Load(id)
	if errors.Is(err, threadstore.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrNoSession, id)
	}
	if err != nil {
		return nil, err
	}
	if _, err := threadstore.RollbackCut(saved.Lines, tp); err != nil {
		return nil, err
	}
	cfg := a.cfg
	open, wasOpen := a.Session(id)
	if wasOpen {
		cfg = cfg.WithSettings(open.s.Settings())
		cfg.Pinned = open.s.Pinned()
		if err := open.Close(); err != nil {
			return nil, fmt.Errorf("kcodex: Rollback: closing %s: %w", id, err)
		}
	}
	var refused error
	tried := false
	s, err := a.open(ctx, id, nil, func() (*Session, error) {
		// The id is held in the table meanwhile: a ResumeID waits.
		tried = true
		if _, refused = a.store.Rollback(tp); refused != nil && !wasOpen {
			return nil, refused
		}
		saved, t, err := a.store.Resume(id)
		if err != nil {
			return nil, errors.Join(refused, err)
		}
		cfg.Restored, cfg.Rollout = session.Restore(saved), t
		return a.start(ctx, cfg), nil
	})
	switch {
	case err != nil:
		return nil, err
	case !tried:
		return nil, fmt.Errorf("kcodex: Rollback: session %s was opened again before it was rolled back", id)
	case refused != nil:
		return s, fmt.Errorf("kcodex: Rollback: %w; the session goes on as it was", refused)
	}
	return s, nil
}
