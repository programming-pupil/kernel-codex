package userinput

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/fragment"
)

// TestNotes: each part of what the user says has its own note, and the words
// are the user's, marks or no marks. Lesson 87.
func TestNotes(t *testing.T) {
	pasted := fragment.Text(fragment.EnvironmentContext, "\n  <cwd>/w</cwd>\n")
	in := Input{Text("看看"), {Path: "a.png", Image: flat(t, 8, 8)}, Text(pasted), Text(closeLabel)}
	it := in.Message()
	if len(it.Notes) != len(it.Content) {
		t.Fatalf("%d notes for %d parts", len(it.Notes), len(it.Content))
	}
	var got []string
	for _, n := range it.Notes {
		got = append(got, n.Kind+" "+n.By.Type)
	}
	want := []string{"user.text user", "images.label harness", "user.image user", "images.label harness", "user.text user", "user.text user"}
	if !slices.Equal(got, want) {
		t.Errorf("noted %q, want %q", got, want)
	}
	if k, ok := fragment.KindOf(Words(pasted).Message()); ok {
		t.Errorf("the user pasted it, and it is noted as %s", k)
	}
	if it := (Input{}).Message(); it.Notes != nil || it.Content != nil {
		t.Errorf("nothing said: %+v", it)
	}
}
