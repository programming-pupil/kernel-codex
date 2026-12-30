package kcodex

import (
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Turns is a page of the turns of session id, as the Agent's store keeps
// them: newest first, unless p.Asc; p.Cursor, the Next of the page
// before, for the page after it. The store reads only the page if it can
// (threadstore.TurnLister: the Local store does, from the end of the
// file back), else reads the session whole, and pages it
// (threadstore.Turns). A session open on the Agent is read as it is kept
// so far: each item is kept before anyone hears of it. Codex's app-server
// pages a thread's turns the same way (thread/turns/list). Lesson 43.
func (a *Agent) Turns(id string, p threadstore.TurnsParams) (*threadstore.TurnPage, error) {
	if a.store == nil {
		return nil, errors.New("kcodex: Turns: no Config.SessionsDir or Config.Store to read the session from")
	}
	return threadstore.Turns(a.store, id, p)
}

// errNoStore: the Agent keeps no session to do what with.
func errNoStore(what string) error {
	return fmt.Errorf("kcodex: %s: no Config.SessionsDir or Config.Store to keep the sessions in", what)
}

// List is a page of the sessions the Agent's store keeps, newest first:
// the open ones too, as written so far. Codex's thread/list. Lesson 44.
func (a *Agent) List(p threadstore.ListParams) (*threadstore.ThreadPage, error) {
	if a.store == nil {
		return nil, errNoStore("List")
	}
	return a.store.List(p)
}

// Search is a page of the sessions in which p.Term was said, by the user
// or the model, with the words around it: the store's own search, if it
// has one (threadstore.Searcher), else each session read back.
// Codex's thread/search. Lesson 44.
func (a *Agent) Search(p threadstore.SearchParams) (*threadstore.SearchPage, error) {
	if a.store == nil {
		return nil, errNoStore("Search")
	}
	return threadstore.Search(a.store, p)
}

// SetName names session id: listed with the name, found by it. Codex's
// thread/name/set. Lesson 44.
func (a *Agent) SetName(id, name string) error {
	if a.store == nil {
		return errNoStore("SetName")
	}
	return a.store.SetName(id, name)
}

// Archive puts session id out of the way (threadstore.Store.Archive). A
// session open on the Agent is closed first, as Codex's app-server shuts
// a loaded thread down before it archives it: else its writer would hold
// it. If it cannot be closed whole, its last lines not written, it is not
// archived: the error says so. Codex's thread/archive. Lesson 44.
func (a *Agent) Archive(id string) error {
	if a.store == nil {
		return errNoStore("Archive")
	}
	if s, ok := a.Session(id); ok {
		if err := s.Close(); err != nil {
			return fmt.Errorf("kcodex: Archive: closing the session: %w", err)
		}
	}
	return a.store.Archive(id)
}

// Unarchive brings archived session id back. Codex's thread/unarchive.
// Lesson 44.
func (a *Agent) Unarchive(id string) error {
	if a.store == nil {
		return errNoStore("Unarchive")
	}
	return a.store.Unarchive(id)
}

// Delete removes session id for good (threadstore.Store.Delete). A
// session open on the Agent is closed first; lines it could not write
// are of no matter: they would be removed. Codex's thread/delete. Lesson
// 44. The outputs it saved go too, whatever store the Agent has; Local removes
// them itself, before its files. Lesson 92.
func (a *Agent) Delete(id string) error {
	if a.store == nil {
		return errNoStore("Delete")
	}
	if s, ok := a.Session(id); ok {
		_ = s.Close()
	}
	if err := a.store.Delete(id); err != nil {
		return err
	}
	return spill.Remove(a.cfg.OutputsDir, id)
}
