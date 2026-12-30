package storetest

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 95: a session whose conversation was made short.

func init() {
	cases = append(cases, struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{"SearchCompacted", searchCompacted})
}

// searchCompacted: what was said is still found, where it was said; the summary,
// and the user's words once more beside it, are no more that was said.
func searchCompacted(t *testing.T, s threadstore.Store) {
	short := []codexapi.Item{userinput.Input{userinput.Text("Fix the login page")}.Message(), fragment.New(fragment.ConversationSummary, "the form's action was wrong: kumquat")}
	id := saying(t, s, Said("user", "Fix the login page"), Said("assistant", "The form posts to /api/session"),
		rollout.Replaced("the form's action was wrong: kumquat", short, 1, 0), Said("user", "and the signup page"))
	for _, term := range []string{"kumquat", "action", "replacement_history"} {
		if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: term})); len(ids) != 0 {
			t.Errorf("%s: %q, want none: not said", term, ids)
		}
	}
	for term, want := range map[string]string{"login": "Fix the login page", "posts": "The form posts to /api/session", "signup": "and the signup page"} {
		got := search(t, s, threadstore.SearchParams{Term: term})
		if ids := hitIDs(got); len(ids) != 1 || ids[0] != id || got.Items[0].Snippet != want || got.Items[0].Title() != "Fix the login page" {
			t.Errorf("%s: %+v, want %q", term, got.Items, want)
		}
	}
}
