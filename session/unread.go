package session

import (
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
)

// Lesson 103: that something cannot be opened is known for sure only when the server has said
// so. A model that is not in the catalog has no comp_hash to go by, and one that is may be
// asked with a key of another organization by now.
//
// There are two kinds of thing. What the server made of the conversation is all that is left
// of it, and has to be made again (unopened.go). A thought is what the model thought before it
// called a tool, or answered: the call, its output, the answer are all there to read without
// it. So it is left out, which costs nothing, and the turn goes on. OpenAI takes the call
// without the thought that led to it (2026-12-31, a real call, with its own id).
//
// It is left out of the requests, and not of the history, or the file: another server may
// open it, the one that made it does, and the user may go back to that.

// unread is what of a session's conversation could not be opened, as the server said.
type unread struct {
	mu sync.Mutex
	// thoughts are those that were in a request that was refused for one of them, by what is
	// in them. All of them: the server names the first it comes to, and there would be a
	// request for each.
	thoughts map[string]bool
	// none: no thought goes out any more. In one turn it was refused twice, with nothing in
	// the second request but what the server had thought itself, a moment ago. Then there is
	// more than one server behind the address, each with a key of its own.
	none bool
	// sealed is what was said to each model that was sent what the server made of the
	// conversation, and could not open it.
	sealed map[string]error
}

func (u *unread) sealedFor(name string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.sealed[name]
}

// goes says whether it goes out: anything but a thought that was refused.
func (u *unread) goes(it codexapi.Item) bool {
	if !isSealedThought(it) {
		return true
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return !u.none && !u.thoughts[it.EncryptedContent]
}

// short forgets what is not in the conversation any more: it was made short, and what took the
// place of all of it can be read.
func (u *unread) short() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.thoughts, u.sealed = nil, nil
}

// thoughtsView is the history without the thoughts that the server does not open. If the API
// has no place for one at all (opens false), without any.
type thoughtsView struct {
	engine.History
	unread *unread
	opens  bool
}

func (v thoughtsView) ForPrompt() []codexapi.Item {
	return slices.DeleteFunc(v.History.ForPrompt(), func(it codexapi.Item) bool {
		return !v.unread.goes(it) || !v.opens && isSealedThought(it)
	})
}

// thoughts is h as it goes out to c's server.
func (c *Config) thoughts(h engine.History, u *unread) engine.History {
	return thoughtsView{History: h, unread: u, opens: model.CapabilitiesOf(c.Engine.Model).Encrypted}
}

// unreadable is what a request was refused for.
type unreadable int

const (
	nothingUnread  unreadable = iota // it was for something else, or there is no such thing in it
	thoughtsUnread                   // a thought, and those that were in it are left out from now on
	sealedUnread                     // what the server made of the conversation: that is made again
)

// notOpened takes note of what the model called name could not open, if that is what err says:
// it is in sent, the conversation as it was sent.
//
// The server may not say which thing it was (compaction_model_incompatible does not need to,
// invalid_encrypted_content has an id most of the time). If it could be either, it is taken
// for a thought first: to leave them out is free, and if it was not that, the server says so
// again.
func (tc *turnContext) notOpened(name string, sent []codexapi.Item, err error) unreadable {
	u, ok := model.AsUnreadable(err)
	if !ok {
		return nothingUnread
	}
	var thoughts []string
	sealed, named := false, u.Sealed
	for _, it := range sent {
		if it.IsSealed() {
			sealed, named = true, named || u.Names(it)
		} else if isSealedThought(it) {
			thoughts = append(thoughts, it.EncryptedContent)
		}
	}
	r := tc.unread
	r.mu.Lock()
	defer r.mu.Unlock()
	if sealed && (named || len(thoughts) == 0) {
		if r.sealed == nil {
			r.sealed = map[string]error{}
		}
		r.sealed[name] = err
		return sealedUnread
	}
	if named || len(thoughts) == 0 {
		return nothingUnread
	}
	if r.thoughts == nil {
		r.thoughts = map[string]bool{}
	}
	for _, t := range thoughts {
		r.thoughts[t] = true
	}
	tc.short.thoughtless++
	r.none = r.none || tc.short.thoughtless > 1
	tc.emit(TurnEvent{engine.ThoughtsLeftOut{N: len(thoughts), Err: err, All: r.none}})
	return thoughtsUnread
}
