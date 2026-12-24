package kcodex

import (
	"context"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 45: a session forked from another. It starts with the other's
// history, all of it or up to a turn, under an id of its own, and goes on
// apart: the other goes on as it was. Codex's thread/fork, and codex fork,
// codex exec fork.

// ForkParams say what Fork takes of the session it forks.
type ForkParams struct {
	// Through takes the history up to the end of turn Through; Before, up
	// to the start of turn Before. Neither: all of it. A turn still
	// running ends no history: Through refuses it; with neither, the
	// fork takes what it has written so far, and says it was stopped
	// there. Codex's thread/fork has lastTurnId and beforeTurnId.
	Through, Before string
	// Copy copies the history into the new session's file. Not set: the
	// file points at the other's, which then cannot be deleted while the
	// fork is there (threadstore.ErrReferenced). Codex's local store
	// points for its paginated threads, and copies for the others.
	Copy bool
}

// Fork starts a new session from session id's history, kept in the
// Agent's store (Config.SessionsDir, Config.Store), up to where p says.
// Its file is written at once, the history in it or pointed at; then the
// session goes on as one resumed does (ResumeID): from that history, with
// the calls left without an output answered "aborted"; and a turn left
// running, said to be stopped (session.Restored.Interrupt).
//
// It runs with the Agent's settings, as a session resumed does: the
// caller picks them. But if session id is open on the Agent, the fork
// runs with the settings it has now, and goes on with the effort its
// requests pinned (Lesson 24): its requests start as the other's do, and
// the server's cache of them serves both. Codex keeps the pin so only for
// its experimental prediction forks; an ordinary one pins afresh. Its
// DynamicTools are those session id has as it is forked (Lessons 66, 67).
//
// The Agent keeps track of the new session, as of one Start opened. With
// no session id in the store, Fork returns ErrNoSession; without a store,
// an error.
func (a *Agent) Fork(ctx context.Context, id string, p ForkParams) (*Session, error) {
	if a.store == nil {
		return nil, errors.New("kcodex: Fork: no Config.SessionsDir to find the session in")
	}
	if !ids.Valid(id) {
		return nil, fmt.Errorf("kcodex: Fork: %q is no session id", id)
	}
	cfg := a.cfg
	if src, ok := a.Session(id); ok {
		cfg = cfg.WithSettings(src.s.Settings())
		cfg.Pinned = src.s.Pinned()
	}
	saved, t, err := a.store.Fork(threadstore.ForkParams{ID: id, Meta: a.newMeta(&cfg),
		Through: p.Through, Before: p.Before, Copy: p.Copy})
	if errors.Is(err, threadstore.ErrNotFound) {
		return nil, fmt.Errorf("%w: %s", ErrNoSession, id)
	}
	if err != nil {
		return nil, err
	}
	r := session.Restore(saved)
	if lines := r.Interrupt(); len(lines) > 0 {
		if err := t.Append(lines...); err != nil {
			_ = t.Close()
			return nil, err
		}
	}
	s := a.goOn(ctx, cfg, saved, r, t)
	a.add(s)
	return s, nil
}
