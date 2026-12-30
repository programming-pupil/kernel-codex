package session

import (
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 60: the conversation has pictures in it, and the model changes to
// one that takes none. The server refuses the request, and every one after
// it, for the pictures go with each. Taking them out of the history would
// lose them for good: the user goes back to the first model, and it says
// it sees nothing. So the history keeps them, and what is sent does not
// have them: in the place of each, a line says there was one, and why it
// is not there. Left out without a word, the words around it would speak
// of a picture nobody sees was ever there.

// picturesView is the history as the turn's model can read it. It is only
// a view, as updatesView is: the history stays as it is. The items are as
// many, and in the same order, so that what counts them (lastTurn) still
// counts right. Codex does it at the same point, on its copy
// (strip_images_when_unsupported, core/src/context_manager/normalize.rs).
type picturesView struct {
	engine.History
	messages string // why no picture of a message is sent; "": they are
	results  string // why none of a tool's result is; "": they are
}

func (v picturesView) ForPrompt() []codexapi.Item {
	items := v.History.ForPrompt()
	for i := range items {
		items[i].Content, items[i].Notes = withoutNoted(items[i].Content, items[i].Notes, v.messages)
		items[i].OutputParts = without(items[i].OutputParts, v.results)
	}
	return items
}

// without is parts with a line in the place of each picture, which says
// why; parts as they are if why is "". The labels around a picture of the
// user's stay: they say which file it is, and a model that cannot see it
// may still ask a tool about it. The line that says a picture was made
// smaller goes with the picture: it is about nothing without it.
func without(parts []codexapi.ContentPart, why string) []codexapi.ContentPart {
	out, _ := withoutNoted(parts, nil, why)
	return out
}

// withoutNoted is without for parts that have notes: what goes takes its note
// with it. Lesson 87.
func withoutNoted(parts []codexapi.ContentPart, notes []codexapi.Note, why string) ([]codexapi.ContentPart, []codexapi.Note) {
	if why == "" || !hasImage(parts) {
		return parts, notes
	}
	noted := len(notes) == len(parts)
	var out []codexapi.ContentPart
	var outNotes []codexapi.Note
	for i, p := range parts {
		var n codexapi.Note
		if noted {
			n = notes[i]
		}
		switch {
		case p.Type == "input_image":
			p, n = omitted(why), imageNote(fragment.ImageOmitted)
		case i > 0 && parts[i-1].Type == "input_image" && strings.HasPrefix(p.Text, resizedFrom):
			continue
		}
		out, outNotes = append(out, p), append(outNotes, n)
	}
	if !noted {
		outNotes = notes
	}
	return out, outNotes
}

// omitted stands where a picture would. The words are Codex's, but for an
// "s" (UnsupportedMedia, core/src/context/unsupported_media.rs).
func omitted(why string) codexapi.ContentPart {
	return codexapi.TextPart("image content omitted because " + why)
}

// pictures is h as model m, asked through c's API, can read it.
func (c *Config) pictures(h engine.History, m models.Info) engine.History {
	_, results := c.toolImages(m)
	return picturesView{History: h, messages: c.noImages(m), results: results}
}
