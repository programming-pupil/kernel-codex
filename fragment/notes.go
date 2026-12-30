package fragment

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 87: what kcodex noted of a message as it was made, read back.

// The names, in the notes, of what kcodex puts around a picture of the user's
// (userinput), or in its place (session). They are in the user's own message.
const (
	ImageLabel   = "images.label"
	ImageResized = "images.resize_notice"     // how much smaller it is than the user's
	ImageOmitted = "images.preparation_error" // why it is not there
)

// note is what New notes of a message of s.
func (s Spec) note() codexapi.Note {
	if s.By.Type == "" {
		s.By.Type = codexapi.ByHarness
	}
	return codexapi.Note{Kind: s.Name, By: s.By}
}

// KindOf is the Kind it was noted as; false if it was not, or not as one of
// these: the user's words, the model's, what a program brought.
func KindOf(it codexapi.Item) (Kind, bool) {
	if len(it.Notes) != 1 {
		return "", false
	}
	i := slices.IndexFunc(specs, func(s Spec) bool { return s.Name == it.Notes[0].Kind })
	if i < 0 {
		return "", false
	}
	return specs[i].Kind, true
}
