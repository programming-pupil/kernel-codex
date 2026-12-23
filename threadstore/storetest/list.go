package storetest

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 44: the tests of List.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"ListNewestFirst", listNewestFirst},
		{"ListByUpdate", listByUpdate},
		{"ListFilters", listFilters},
		{"ListBadCursor", listBadCursor},
		{"SetNameListed", setNameListed},
		{"SetNameRefused", setNameRefused},
	}...)
}

// session makes a session with meta, kept: its first message n. It waits
// a little first, so that each session starts, and is written to, at a
// time of its own: the times of a store's lines are to the millisecond.
func session(t *testing.T, s threadstore.Store, meta rollout.SessionMeta, n int) string {
	t.Helper()
	time.Sleep(2 * time.Millisecond)
	th, err := s.Create(meta)
	must(t, "Create", err)
	must(t, "Append", th.Append(Item(n)))
	must(t, "Persist", th.Persist())
	must(t, "Close", th.Close())
	return meta.ID
}

// IDs are the ids of a page's sessions, in order.
func IDs(p *threadstore.ThreadPage) []string {
	var out []string
	for _, i := range p.Items {
		out = append(out, i.ID)
	}
	return out
}

func list(t *testing.T, s threadstore.Store, p threadstore.ListParams) *threadstore.ThreadPage {
	t.Helper()
	page, err := s.List(p)
	must(t, "List", err)
	return page
}

func wantIDs(t *testing.T, what string, got *threadstore.ThreadPage, want ...string) {
	t.Helper()
	if !slices.Equal(IDs(got), want) {
		t.Fatalf("%s: %q, want %q", what, IDs(got), want)
	}
}

// listNewestFirst: newest first, a page at a time; the cursor goes on
// after the last of a page, though a session started in between: none
// shown twice, none missed. A session not persisted is not listed.
func listNewestFirst(t *testing.T, s threadstore.Store) {
	var made []string
	for n := range 5 {
		made = append(made, session(t, s, Meta(ids.NewV7()), n))
	}
	_, pending := create(t, s) // never persisted: nothing of it is kept
	defer pending.Close()
	p1 := list(t, s, threadstore.ListParams{PageSize: 2})
	wantIDs(t, "page 1", p1, made[4], made[3])
	if p1.Next == "" {
		t.Fatal("page 1: no Next, with three more sessions")
	}
	newest := session(t, s, Meta(ids.NewV7()), 5)
	p2 := list(t, s, threadstore.ListParams{PageSize: 2, Cursor: p1.Next})
	wantIDs(t, "page 2, a session started since page 1", p2, made[2], made[1])
	p3 := list(t, s, threadstore.ListParams{PageSize: 2, Cursor: p2.Next})
	wantIDs(t, "page 3", p3, made[0])
	if p3.Next != "" {
		t.Errorf("page 3: Next %q, with no session after it", p3.Next)
	}
	all := list(t, s, threadstore.ListParams{})
	wantIDs(t, "all, listed again", all, newest, made[4], made[3], made[2], made[1], made[0])
	if i := all.Items[0]; i.Preview != "5" || i.Cwd != "/work" || i.Provider != "openai" || i.Source != "exec" || i.CreatedAt.IsZero() || i.UpdatedAt.IsZero() {
		t.Errorf("the newest: %+v, want its first message, where it ran, its provider and its times", i)
	}
}

// listByUpdate: sorted by when each was last written to, a session
// written to again comes first; by when they started, it does not move.
func listByUpdate(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	b := session(t, s, Meta(ids.NewV7()), 2)
	c := session(t, s, Meta(ids.NewV7()), 3)
	time.Sleep(2 * time.Millisecond)
	_, th, err := s.Resume(a)
	must(t, "Resume", err)
	must(t, "Append", th.Append(Item(4)))
	must(t, "Close", th.Close())
	wantIDs(t, "by update", list(t, s, threadstore.ListParams{Sort: threadstore.UpdatedAt}), a, c, b)
	wantIDs(t, "by start", list(t, s, threadstore.ListParams{Sort: threadstore.CreatedAt}), c, b, a)
}

// listFilters: by where a session last ran, the provider it asks, a word
// of its title, as it is written.
func listFilters(t *testing.T, s threadstore.Store) {
	work := session(t, s, Meta(ids.NewV7()), 1)
	m := Meta(ids.NewV7())
	m.Cwd, m.ModelProvider = "/other", "oss"
	other := session(t, s, m, 2)
	wantIDs(t, "cwd /work", list(t, s, threadstore.ListParams{Cwd: "/work"}), work)
	wantIDs(t, "provider oss", list(t, s, threadstore.ListParams{Provider: "oss"}), other)
	wantIDs(t, "cwd nowhere", list(t, s, threadstore.ListParams{Cwd: "/nowhere"}))

	th, err := s.Create(Meta(ids.NewV7()))
	must(t, "Create", err)
	must(t, "Append", th.Append(rollout.Item{Type: rollout.ResponseItemLine, Payload: map[string]any{
		"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "Fix the Login page"}},
	}}))
	must(t, "Persist", th.Persist())
	must(t, "Close", th.Close())
	got := list(t, s, threadstore.ListParams{Title: "Login"})
	if len(got.Items) != 1 || got.Items[0].Title() != "Fix the Login page" {
		t.Errorf("title Login: %+v, want the session whose first message has Login in it", got.Items)
	}
	wantIDs(t, "title login", list(t, s, threadstore.ListParams{Title: "login"})) // the case counts, as in Codex
}

// listBadCursor: a cursor that is none, or of a list sorted otherwise, is
// refused.
func listBadCursor(t *testing.T, s threadstore.Store) {
	for n := range 3 {
		session(t, s, Meta(ids.NewV7()), n)
	}
	p := list(t, s, threadstore.ListParams{PageSize: 1})
	for _, c := range []struct {
		what string
		p    threadstore.ListParams
	}{
		{"a cursor that is none", threadstore.ListParams{Cursor: "not-a-cursor"}},
		{"a cursor of a list by start, by update", threadstore.ListParams{Cursor: p.Next, Sort: threadstore.UpdatedAt}},
	} {
		if _, err := s.List(c.p); !errors.Is(err, threadstore.ErrInvalidCursor) {
			t.Errorf("%s: %v, want ErrInvalidCursor", c.what, err)
		}
	}
}

// setNameListed: a session named is listed with its name, its title;
// named again, with the last name: found by it, not by the one before.
func setNameListed(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	b := session(t, s, Meta(ids.NewV7()), 2)
	must(t, "SetName", s.SetName(a, "  login fix "))
	got := list(t, s, threadstore.ListParams{})
	wantIDs(t, "listed", got, b, a)
	if i := got.Items[1]; i.Name != "login fix" || i.Title() != "login fix" || i.Preview != "1" {
		t.Errorf("named: %+v, title %q; want its name, without the spaces, as its title", i, i.Title())
	}
	if i := got.Items[0]; i.Name != "" || i.Title() != "2" {
		t.Errorf("not named: %+v, title %q; want its first message", i, i.Title())
	}
	must(t, "SetName", s.SetName(a, "login done"))
	wantIDs(t, "by the name before", list(t, s, threadstore.ListParams{Name: "login fix"}))
	wantIDs(t, "by its name", list(t, s, threadstore.ListParams{Name: "login done"}), a)
	wantIDs(t, "a word of its name", list(t, s, threadstore.ListParams{Title: "done"}), a)
}

// setNameRefused: no name, or no such session, is refused; a session not
// kept yet is no session.
func setNameRefused(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	if err := s.SetName(a, "   "); err == nil || !strings.Contains(err.Error(), "thread name must not be empty") {
		t.Errorf("SetName of spaces: %v, want Codex's words", err)
	}
	if err := s.SetName(ids.NewV7(), "x"); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("SetName of no session: %v, want ErrNotFound", err)
	}
	id, pending := create(t, s)
	defer pending.Close()
	if err := s.SetName(id, "x"); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("SetName of a session not persisted: %v, want ErrNotFound", err)
	}
	wantIDs(t, "listed", list(t, s, threadstore.ListParams{}), a)
}
