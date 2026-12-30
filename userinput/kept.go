package userinput

import (
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 95: what is kept of a message of the user's when the conversation it
// was in gives way to a summary. It stays theirs: a message made anew has to say
// so, or the next summary takes it for kcodex's words.

// Theirs is what the user said in it, a message of theirs (ByUser), and in the
// place of each picture that there was one, and why it is not there. What
// somebody else put in the message goes; the labels around a picture stay, for
// they say which file it was.
func Theirs(it codexapi.Item, noPicture string) codexapi.Item {
	noted := len(it.Notes) == len(it.Content)
	var parts []codexapi.ContentPart
	var notes []codexapi.Note
	for i, p := range it.Content {
		var n codexapi.Note
		if noted {
			if n = it.Notes[i]; !fragment.ByUser(n) || n.Kind == fragment.ImageResized { // about a picture that is not there
				continue
			}
		}
		if p.Type == "input_image" {
			p, n = codexapi.TextPart(noPicture), codexapi.Note{Kind: fragment.ImageOmitted, By: codexapi.Author{Type: codexapi.ByHarness}}
		}
		parts, notes = append(parts, p), append(notes, n)
	}
	it.Content = parts
	if noted {
		it.Notes = notes
	}
	return it
}

// Shorten is it, a message of text alone, in no more than n tokens: the start
// and the end of what it says, and between them how much is gone
// (excerpt.Middle).
func Shorten(it codexapi.Item, n int64) codexapi.Item {
	var words []string
	for _, p := range it.Content {
		words = append(words, p.Text)
	}
	text := strings.Join(words, "\n")
	it.Notes = []codexapi.Note{{Kind: codexapi.UserText, By: codexapi.Author{Type: codexapi.ByUser}}}
	const marker = 8 // about what it takes to say how much is gone
	for room := n; room > 0; room -= marker {
		it.Content = []codexapi.ContentPart{codexapi.TextPart(excerpt.Middle(text, excerpt.InTokens(room)))}
		if tokencount.Item(it) <= n {
			break
		}
	}
	return it
}
