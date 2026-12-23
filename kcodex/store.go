package kcodex

import (
	"errors"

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
