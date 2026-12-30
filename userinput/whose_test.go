package userinput

import (
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// TestWhose: whose a message in the user's voice is, and what they said in it.
// What cannot be made out is theirs. Lesson 87.
func TestWhose(t *testing.T) {
	marked := fragment.Text(fragment.EnvironmentContext, "\n  <cwd>/w</cwd>\n")
	note := func(kind, by string) codexapi.Note { return codexapi.Note{Kind: kind, By: codexapi.Author{Type: by}} }
	const where = "environments.environment_context"
	words := []string{marked}
	for _, tt := range []struct {
		name   string
		notes  []codexapi.Note
		byUser bool
	}{
		{"noted as pasted", []codexapi.Note{note("user.text", "user")}, true},
		{"noted as kcodex's", []codexapi.Note{note(where, "harness")}, false},
		{"no notes, from before", nil, false}, // by its marks
		{"notes for no part", []codexapi.Note{}, true},
		{"notes for more parts", []codexapi.Note{note(where, "harness"), note(where, "harness")}, true},
		{"a name of a later version, kcodex's", []codexapi.Note{note("weather.today", "harness")}, false},
		{"a name of a later version, nobody's", []codexapi.Note{note("weather.today", "unknown")}, true},
		{"a name of a later version, a new sort of author's", []codexapi.Note{note("weather.today", "robot")}, false},
		{"a name we know, nobody's", []codexapi.Note{note(where, "unknown")}, false},
		{"what a program brought, nobody's", []codexapi.Note{note("additional_content.ticket", "")}, false},
		{"what a program brought", []codexapi.Note{note("additional_content.ticket", "program")}, false},
		{"what the user says in a way of a later version", []codexapi.Note{note("user.shout", "unknown")}, true},
		{"the halves disagree", []codexapi.Note{note("user.text", "harness")}, true},
		{"the halves disagree the other way", []codexapi.Note{note(where, "user")}, true},
	} {
		it := codexapi.Item{Type: "message", Role: "user", Content: []codexapi.ContentPart{codexapi.TextPart(marked)}, Notes: tt.notes}
		if got := ByUser(it); got != tt.byUser {
			t.Errorf("%s: the user's: %t, want %t", tt.name, got, tt.byUser)
		}
		got, _ := SaidIn(it)
		if tt.byUser && !reflect.DeepEqual(got, words) || !tt.byUser && got != nil {
			t.Errorf("%s: said %q", tt.name, got)
		}
		it.Role = "developer"
		if ByUser(it) {
			t.Errorf("%s: a developer's message is the user's", tt.name)
		}
	}
}

// TestSaidInPictures: what kcodex puts around the pictures is nobody's words,
// and a picture that could not be sent was sent all the same.
func TestSaidInPictures(t *testing.T) {
	in := Input{Image(flat(t, 8, 8)), Text("哪张对？"), Text(closeLabel), {Path: "b.png", Image: flat(t, 8, 8)}}
	it := in.Message()
	it.Content[1] = codexapi.TextPart("image content omitted because it could not be processed")
	it.Notes[1].Kind, it.Notes[1].By.Type = fragment.ImageOmitted, codexapi.ByHarness
	words, n := SaidIn(it)
	if want := []string{"哪张对？", closeLabel}; !reflect.DeepEqual(words, want) || n != 2 {
		t.Errorf("said %q with %d pictures, want %q with 2", words, n, want)
	}
	only := Input{Image(flat(t, 8, 8))}.Message()
	only.Content[1], only.Notes[1] = it.Content[1], it.Notes[1]
	if words, n := SaidIn(only); !ByUser(only) || words != nil || n != 1 {
		t.Errorf("a picture alone, that could not be sent: said %q with %d", words, n)
	}
	model := codexapi.Item{Type: "message", Role: "assistant", Content: []codexapi.ContentPart{{Type: "output_text", Text: "第二张。"}}}
	if words, _ := SaidIn(model); ByUser(model) || !reflect.DeepEqual(words, []string{"第二张。"}) {
		t.Errorf("the model said %q", words)
	}
}
