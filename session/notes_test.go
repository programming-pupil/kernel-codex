package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 87.

func kindsOf(notes []codexapi.Note) []string {
	var out []string
	for _, n := range notes {
		out = append(out, n.Kind)
	}
	return out
}

// TestNotesFollowThePictures: a picture that is made smaller has a line after
// it, one that cannot be sent has a line in its place, and one the model
// cannot see loses both: what comes after it keeps its own note.
func TestNotesFollowThePictures(t *testing.T) {
	said := userinput.Input{userinput.Text("这两张哪张对？"), userinput.Image(flat(t, 7000, 64)), userinput.Image([]byte("不是图")), userinput.Text("说说看")}.Message()
	ready := readyImages([]codexapi.Item{said}, images.High)[0]
	label := "images.label"
	want := []string{"user.text", label, "user.image", "images.resize_notice", label, label, "images.preparation_error", label, "user.text"}
	if got := kindsOf(ready.Notes); !slices.Equal(got, want) || len(ready.Content) != len(want) {
		t.Fatalf("%d parts, noted %q; want %q", len(ready.Content), got, want)
	}
	if len(said.Notes) != len(said.Content) {
		t.Errorf("the notes of what was given were changed: %q", kindsOf(said.Notes))
	}
	content, notes := withoutNoted(ready.Content, ready.Notes, "you do not support image inputs")
	want = []string{"user.text", label, "images.preparation_error", label, label, "images.preparation_error", label, "user.text"}
	if got := kindsOf(notes); !slices.Equal(got, want) || len(content) != len(want) {
		t.Errorf("for a model that sees none: %d parts, noted %q; want %q", len(content), got, want)
	}
	bare := said
	bare.Notes = nil // from a file of a kcodex before
	if got := readyImages([]codexapi.Item{bare}, images.High)[0]; got.Notes != nil {
		t.Errorf("notes made up for what has none: %q", kindsOf(got.Notes))
	}
}

// TestSearchTailPasted: a search goes by what the user said, if it looks like
// kcodex's words too; and not by what kcodex wrote.
func TestSearchTailPasted(t *testing.T) {
	pasted := "<environment_context>\n  <cwd>/w</cwd>\n</environment_context>"
	own := fragment.New(fragment.EnvironmentContext, "\n  <cwd>/w</cwd>\n")
	if own.Content[0].Text != pasted {
		t.Fatalf("kcodex says %q", own.Content[0].Text)
	}
	tail := searchTail([]codexapi.Item{own, userinput.Words(pasted).Message(), own, userinput.Words("这是什么？").Message()})
	if len(tail) != 2 || tail[0].Content[0].Text != pasted || tail[1].Content[0].Text != "这是什么？" {
		t.Errorf("the search has %+v", tail)
	}
}
