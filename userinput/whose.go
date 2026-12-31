package userinput

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 87: which messages in the user's voice are theirs. Up to then it went
// by the marks (ByKcodex): a user who pasted "<environment_context>…" to ask
// about it had said nothing, and their session had no title, was not found by
// those words, and left the question open that they had answered.
//
// Where it cannot be told, the words are the user's. To take kcodex's words for
// theirs puts a line too many in a list; to take theirs for kcodex's loses
// them, and nobody is told. Whether the user allowed something is another
// question, with another answer: there, to take what cannot be told for a yes
// would be to do what nobody allowed.

// ByUser says whether it is a message of the user's own: their words, or their
// pictures. It goes by the notes; for one without any, from a file of a kcodex
// before, by the marks, as that one did.
func ByUser(it codexapi.Item) bool {
	switch {
	case it.Type != "message" || it.Role != fragment.User:
		return false
	case it.Notes == nil:
		return !ByKcodex(it.Content)
	case len(it.Notes) != len(it.Content): // which is whose, nobody can say
		return true
	case len(it.Notes) == 1 && it.Notes[0].Kind == fragment.Of(fragment.SaidBefore).Name:
		return false // Lesson 109: their words, but it was another session they said them in
	}
	return slices.ContainsFunc(it.Notes, fragment.ByUser)
}

// SaidIn is what a person said in a message, the user or the model, and how
// many pictures came with it: none in one that kcodex, or the program, wrote
// in the user's place.
func SaidIn(it codexapi.Item) (words []string, pictures int) {
	switch {
	case it.Role != fragment.User:
		return said(it.Content)
	case !ByUser(it):
		return nil, 0
	case len(it.Notes) != len(it.Content):
		return said(it.Content)
	}
	for i, p := range it.Content {
		n := it.Notes[i]
		switch {
		case p.Type == "input_image", n.Kind == fragment.ImageOmitted: // they sent one, whatever became of it
			pictures++
		case strings.HasPrefix(n.Kind, fragment.Images), !fragment.ByUser(n): // a label, say
		case p.Type == "input_text":
			words = append(words, asRead(p.Text))
		}
	}
	return words, pictures
}
