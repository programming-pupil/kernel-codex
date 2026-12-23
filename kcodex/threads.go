package kcodex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 41: one process, many sessions. A program that serves several
// users, or a user who works in several conversations at once, opens many
// sessions on one Agent; then something has to know which are open: to
// find one by its id, to list them, to close them all as the program
// ends. The Agent keeps that table. Codex's ThreadManager keeps the same
// (core/src/thread_manager.rs: a map from thread id to thread, behind a
// lock, in thread_manager/registry.rs).
//
// A session goes into the table as it starts, and out of it once it is
// over. Out of it means out only if it is still the one under its id:
// by the time a session that is over is taken out, the same conversation
// may have been opened again under that id, and taking "the session with
// that id" out would take out the new one, which runs on unseen. Codex
// takes a thread out the same way, when the cleanup is late
// (remove_thread_if_matches).
//
// A conversation is open once in the process: whoever resumes it while it
// is open gets the session open. Its writer lock (Lesson 39) would refuse
// a second session anyway, "already has an active writer"; but the session
// is open right here, and the caller wants it, not an error. Where kcodex
// has no flock, the lock refuses nothing, and two sessions would write one
// file. So ResumeID looks in the table before it takes the lock or reads
// the file. Looking and opening are not one step, though: two callers may
// look at once, find nothing, and both open. So the first puts a
// placeholder in the table, under the id, before it opens; whoever comes
// while it opens waits for it, and gets the session it opened. Codex
// looks in its table first too, and hands back the thread running
// (spawn_thread_inner); two that start one thread at once both get as far
// as putting it in the table, where the second is refused, "already
// running" (finalize_thread_spawn).

// ErrNoSession: ResumeID found no file of the session under
// Config.SessionsDir.
var ErrNoSession = errors.New("kcodex: no such session")

// entry is a session in the Agent's table, or one being opened: s is nil
// until ready is closed, and stays nil if the opening failed (the entry
// is out of the table by then).
type entry struct {
	ready chan struct{}
	s     *Session
}

// opened is the ready of the entry of a session open as it went in.
var opened = func() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

// add puts s, just started, in the table, under its id. It takes out the
// sessions that are over first: one whose ctx ended is over without a
// Close to take it out.
func (a *Agent) add(s *Session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweepLocked()
	a.sessions[s.ID()] = &entry{ready: opened, s: s}
}

// forget takes s out of the table, once it is over: if the table still
// has it under its id, and not another session by then.
func (a *Agent) forget(s *Session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.sessions[s.ID()]; e != nil && e.s == s {
		delete(a.sessions, s.ID())
	}
}

// sweepLocked takes out of the table the sessions that are over. a.mu is
// held.
func (a *Agent) sweepLocked() {
	for id, e := range a.sessions {
		if e.s != nil && e.s.over() {
			delete(a.sessions, id)
		}
	}
}

// Session is the session open on the Agent under id, if there is one: a
// session started (Start) or resumed (Resume) on it, and not over. Codex's
// ThreadManager::get_thread. Lesson 41.
func (a *Agent) Session(id string) (*Session, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.sessions[id]
	if e == nil || e.s == nil || e.s.over() {
		return nil, false // a session still being opened is not open yet
	}
	return e.s, true
}

// Sessions are the ids of the sessions open on the Agent, sorted: an id
// begins with the time its session started, to the millisecond (Lesson
// 30), so the ones that started first come first. Codex's
// list_thread_ids, which says them in no order. Lesson 41.
func (a *Agent) Sessions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweepLocked()
	ids := make([]string, 0, len(a.sessions))
	for id, e := range a.sessions {
		if e.s != nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// over says whether the session is over: closed, suspended, or its ctx
// ended.
func (s *Session) over() bool {
	select {
	case <-s.s.Done():
		return true
	default:
		return false
	}
}

// ResumeID opens again the session id, from its file under
// Config.SessionsDir, to go on from it: Resume, but it finds the file,
// and takes its writer lock, itself. A session open on the Agent under id
// (Session) is not opened again: ResumeID returns it. One that is closing
// is let close first, then opened anew. Two ResumeID of one session at
// once open it once: the one that comes second waits for the first, and
// gets the session it opened. With no file of the session, it returns
// ErrNoSession; without Config.SessionsDir, an error.
//
// The session lasts until Close, or until the ctx of the call that opened
// it ends: give a ctx that lasts as long as the session is to. Codex's
// ThreadManager resumes the same way: a thread running in the process is
// handed back (resume_thread_with_history). Lesson 41.
func (a *Agent) ResumeID(ctx context.Context, id string) (*Session, error) {
	if a.sessionsDir == "" {
		return nil, errors.New("kcodex: ResumeID: no Config.SessionsDir to find the session in")
	}
	if !ids.Valid(id) {
		return nil, fmt.Errorf("kcodex: ResumeID: %q is no session id", id)
	}
	return a.open(ctx, id, nil, func() (*Session, error) {
		path, err := rollout.Find(a.sessionsDir, id)
		if err != nil {
			return nil, err
		}
		if path == "" {
			return nil, fmt.Errorf("%w: %s", ErrNoSession, id)
		}
		saved, err := rollout.Open(path, rollout.LockDir(a.sessionsDir))
		if err != nil {
			return nil, err
		}
		s, err := a.resume(ctx, saved)
		if err != nil {
			saved.Release()
		}
		return s, err
	})
}

// open returns the session id open on the Agent, or opens it with load
// and puts it in the table. saved, if not nil, is the file the caller has
// read back to open it with (Resume): a session open already must be
// writing that file, and saved's lock, if it holds one, is let go of.
func (a *Agent) open(ctx context.Context, id string, saved *rollout.Saved, load func() (*Session, error)) (*Session, error) {
	for {
		a.mu.Lock()
		e := a.sessions[id]
		if e == nil {
			// The id is free: hold it while opening, so that whoever
			// comes meanwhile waits instead of opening it too.
			e = &entry{ready: make(chan struct{})}
			a.sessions[id] = e
			a.mu.Unlock()
			if a.beforeLoad != nil {
				a.beforeLoad(id)
			}
			s, err := load()
			a.mu.Lock()
			if err != nil {
				delete(a.sessions, id) // free again
			} else {
				e.s = s
			}
			close(e.ready)
			a.mu.Unlock()
			return s, err
		}
		a.mu.Unlock()
		select {
		case <-e.ready: // opened, or its opening failed
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		s := e.s
		switch {
		case s == nil:
			continue // that opening failed: try this one
		case s.closing.Load():
			select { // let it close, then open it anew
			case <-s.s.Done():
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			a.forget(s)
			continue
		case s.over():
			a.forget(s) // over, and not taken out yet
			continue
		}
		if saved != nil {
			if filepath.Clean(saved.Path) != filepath.Clean(s.RolloutPath()) {
				return nil, fmt.Errorf("kcodex: session %s is open already, writing %s, not %s", id, s.RolloutPath(), saved.Path)
			}
			saved.Release()
		}
		return s, nil
	}
}
