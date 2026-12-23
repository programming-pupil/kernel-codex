package kcodex

import (
	"slices"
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

// entry is a session in the Agent's table.
type entry struct {
	s *Session
}

// add puts s, just started, in the table, under its id. It takes out the
// sessions that are over first: one whose ctx ended is over without a
// Close to take it out.
func (a *Agent) add(s *Session) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweepLocked()
	a.sessions[s.ID()] = &entry{s: s}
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
		if e.s.over() {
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
	if e == nil || e.s.over() {
		return nil, false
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
	for id := range a.sessions {
		ids = append(ids, id)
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
