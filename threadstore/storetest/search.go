package storetest

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 44: the tests of Search, through threadstore.Search: a store's
// own, if it is a Searcher.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"SearchSaid", searchSaid},
		{"SearchPages", searchPages},
		{"SearchArchived", searchArchived},
		{"SearchFork", searchFork},
		{"SearchPictures", searchPictures}, // Lesson 60
	}...)
}

// Said is a line of a message, of role, saying text.
func Said(role, text string) rollout.Item {
	part := "input_text"
	if role == "assistant" {
		part = "output_text"
	}
	return rollout.Item{Type: rollout.ResponseItemLine, Payload: map[string]any{
		"type": "message", "role": role, "content": []any{map[string]any{"type": part, "text": text}}}}
}

// saying makes a session, kept, whose lines are items.
func saying(t *testing.T, s threadstore.Store, items ...rollout.Item) string {
	t.Helper()
	id := ids.NewV7()
	th, err := s.Create(Meta(id))
	must(t, "Create", err)
	must(t, "Append", th.Append(items...))
	must(t, "Persist", th.Persist())
	must(t, "Close", th.Close())
	return id
}

func search(t *testing.T, s threadstore.Store, p threadstore.SearchParams) *threadstore.SearchPage {
	t.Helper()
	page, err := threadstore.Search(s, p)
	must(t, "Search", err)
	return page
}

func hitIDs(p *threadstore.SearchPage) []string {
	var out []string
	for _, h := range p.Items {
		out = append(out, h.ID)
	}
	return out
}

// searchSaid: what the user or the model said is found, in any case,
// quotes and all, with the words around it; not a developer message, a
// tool's output, a JSON key.
func searchSaid(t *testing.T, s threadstore.Store) {
	login := saying(t, s, Said("user", "Fix the login page"), Said("assistant", "The   login form\\nposts to /api/session"))
	saying(t, s, Said("user", "Write the release notes"))
	quoted := saying(t, s, Said("user", `say "hello" <twice>`))
	saying(t, s, Said("developer", "never log in as root"),
		rollout.Item{Type: rollout.ResponseItemLine, Payload: map[string]any{
			"type": "function_call_output", "call_id": "c1", "output": "login.go\nmain.go"}},
		Said("user", "list the files"))

	got := search(t, s, threadstore.SearchParams{Term: "LOGIN"})
	if ids := hitIDs(got); len(ids) != 1 || ids[0] != login {
		t.Fatalf("LOGIN: %q, want the session that said it, only", ids)
	}
	if h := got.Items[0]; h.Snippet != "Fix the login page" || h.Title() != "Fix the login page" {
		t.Errorf("LOGIN: %+v, want the first place it was said, as the snippet", h)
	}
	if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: `"hello" <tw`})); len(ids) != 1 || ids[0] != quoted {
		t.Errorf(`"hello" <tw: %q, want the session that said it, its quotes escaped in the file`, ids)
	}
	for _, term := range []string{"role", "input_text", "main.go", "root"} {
		if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: term})); len(ids) != 0 {
			t.Errorf("%s: %q, want none: not said", term, ids)
		}
	}
	if _, err := threadstore.Search(s, threadstore.SearchParams{}); err == nil || !strings.Contains(err.Error(), "requires search_term") {
		t.Errorf("Search for nothing: %v, want refused", err)
	}
}

// searchPictures: the label around a picture is not what the user said,
// and neither is the picture: searching for a word of one finds nothing.
// The words beside it are found, and are the title.
func searchPictures(t *testing.T, s threadstore.Store) {
	const url = "data:image/png;base64,iVBORw0KGgoLOGIN"
	id := saying(t, s, rollout.Item{Type: rollout.ResponseItemLine, Payload: map[string]any{
		"type": "message", "role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": `<image name=[Image #1] path="login.png">`},
			map[string]any{"type": "input_image", "image_url": url},
			map[string]any{"type": "input_text", "text": "</image>"},
			map[string]any{"type": "input_text", "text": "Why is the button gray?"}}}})
	for _, term := range []string{"login", "image", "base64"} {
		if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: term})); len(ids) != 0 {
			t.Errorf("%s: %q, want none: not said", term, ids)
		}
	}
	got := search(t, s, threadstore.SearchParams{Term: "button"})
	if ids := hitIDs(got); len(ids) != 1 || ids[0] != id {
		t.Fatalf("button: %q, want the session", ids)
	}
	if h := got.Items[0]; h.Snippet != "Why is the button gray?" || h.Title() != "Why is the button gray?" {
		t.Errorf("button: %+v", h)
	}
}

// searchPages: a search is listed a page at a time, newest first, as a
// list is; its cursor goes on after the last of a page.
func searchPages(t *testing.T, s threadstore.Store) {
	var made []string
	for range 5 {
		made = append(made, session(t, s, Meta(ids.NewV7()), 0))
		saying(t, s, Said("user", "nothing here"))
	}
	p1 := search(t, s, threadstore.SearchParams{Term: "0", PageSize: 2})
	p2 := search(t, s, threadstore.SearchParams{Term: "0", PageSize: 2, Cursor: p1.Next})
	p3 := search(t, s, threadstore.SearchParams{Term: "0", PageSize: 2, Cursor: p2.Next})
	got := append(append(hitIDs(p1), hitIDs(p2)...), hitIDs(p3)...)
	want := []string{made[4], made[3], made[2], made[1], made[0]}
	if strings.Join(got, " ") != strings.Join(want, " ") || p1.Next == "" || p3.Next != "" {
		t.Errorf("pages: %q (a Next after each: %v, %v, %v), want %q", got, p1.Next != "", p2.Next != "", p3.Next != "", want)
	}
}

// searchArchived: an archived session is found among the archived only.
func searchArchived(t *testing.T, s threadstore.Store) {
	a := saying(t, s, Said("user", "the old deploy script"))
	b := saying(t, s, Said("user", "the new deploy script"))
	must(t, "Archive", s.Archive(a))
	if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: "deploy"})); len(ids) != 1 || ids[0] != b {
		t.Errorf("deploy: %q, want %s only", ids, b)
	}
	page, err := threadstore.Search(s, threadstore.SearchParams{Term: "deploy", Archived: true})
	if _, ok := s.(threadstore.Searcher); !ok {
		return // it cannot search them: its archived sessions cannot be read back
	}
	must(t, "Search archived", err)
	if ids := hitIDs(page); len(ids) != 1 || ids[0] != a || !page.Items[0].Archived {
		t.Errorf("deploy, archived: %q, want %s", ids, a)
	}
}

// searchFork: what a fork took from its source is found in it too (Lesson
// 46), whether the store copied the history or points at it: a session
// rolled back keeps its history the same way.
func searchFork(t *testing.T, s threadstore.Store) {
	src := saying(t, s, Said("user", "Fix the login page"))
	for _, cp := range []bool{false, true} {
		id := ids.NewV7()
		_, th, err := s.Fork(threadstore.ForkParams{ID: src, Meta: Meta(id), Copy: cp})
		must(t, "Fork", err)
		must(t, "Append", th.Append(Said("user", "and the signup page")))
		must(t, "Persist", th.Persist())
		must(t, "Close", th.Close())
		got := search(t, s, threadstore.SearchParams{Term: "login"})
		// Made in the same millisecond, the two may be listed either
		// way round: only which are found is checked.
		if ids := hitIDs(got); len(ids) != 2 || !slices.Contains(ids, id) || !slices.Contains(ids, src) {
			t.Errorf("login, Copy %v: %q, want the fork and its source", cp, ids)
		}
		for _, h := range got.Items {
			if h.Snippet != "Fix the login page" {
				t.Errorf("login, Copy %v: the snippet of %s is %q", cp, h.ID, h.Snippet)
			}
		}
		if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: "signup"})); len(ids) != 1 || ids[0] != id {
			t.Errorf("signup, Copy %v: %q, want the fork only", cp, ids)
		}
		must(t, "Delete", s.Delete(id))
	}
}
