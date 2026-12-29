package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/hostcontext"
)

// Lesson 82: with what the user says comes what the program knows.

// utterance is what came in at once: the user's message, and what the program
// brought with it. A message with no Content: the user said nothing. While a
// turn runs, what a script said comes in too (Lesson 73): that is no message.
type utterance struct {
	codexapi.Item
	brought []hostcontext.Context
}

// silent is whether nothing was said: there is no item of it.
func (u utterance) silent() bool {
	return u.Type == "" || u.Type == "message" && len(u.Content) == 0
}

func (u utterance) isEmpty() bool { return u.silent() && len(u.brought) == 0 }

// after is u as the history gets it, after items: what the model does not know
// yet of what was brought, then what the user said. Which that is, is known
// only now, not when u came in: the turn may have been told in between. tooLong
// hears the key of each that was cut.
func (u utterance) after(items []codexapi.Item, asMessages bool, tooLong func(key string)) []codexapi.Item {
	said, cut := hostcontext.Tell(items, u.brought, asMessages)
	for _, key := range cut {
		tooLong(key)
	}
	if !u.silent() {
		said = append(said, u.Item)
	}
	return said
}

// allAfter are us as the history gets them, one after the other, after items.
func allAfter(us []utterance, items []codexapi.Item, asMessages bool, tooLong func(key string)) []codexapi.Item {
	var said []codexapi.Item
	for _, u := range us {
		said = append(said, u.after(slices.Concat(items, said), asMessages, tooLong)...)
	}
	return said
}
