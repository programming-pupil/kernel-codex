package fragment

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 87: what kcodex noted of a message as it was made, read back.

// The names, in the notes, of what kcodex puts around a picture of the user's
// (userinput), or in its place (session). They are in the user's own message,
// and all start with Images.
const (
	Images       = "images."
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

// ByUser says whether a part noted n is something the user said or sent. What
// cannot be made out is: a name nobody knows, and no author. So is what kcodex
// put in the place of a picture of theirs, or around one: they sent the
// picture. Codex's is_user_authorization_message
// (core/src/context/contextual_user_message.rs) leans the same way.
func ByUser(n codexapi.Note) bool {
	switch {
	case n.By.Type == codexapi.ByUser, strings.HasPrefix(n.Kind, codexapi.UserKind), strings.HasPrefix(n.Kind, Images):
		return true
	case n.By.Type != codexapi.ByUnknown && n.By.Type != "":
		return false
	}
	return !strings.HasPrefix(n.Kind, brought) && !slices.ContainsFunc(specs, func(s Spec) bool { return s.Name == n.Kind })
}
