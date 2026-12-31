package rollout

import (
	"encoding/json"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 101: what tools returned long ago gives way to a few lines each. The lines that
// have all of it stay as they are, for a file only grows, and whoever wants to know what
// the model had read by then finds it there. One line more says what it reads from here on:
// for each of them the short one, all in one line, so that a process that dies as it writes
// has done it to all of them or to none.

// ShortenedLine is results of tools made short: Shortened. Codex has no such line. A kcodex
// from before Lesson 101 skips it, as it does every line it does not know, and goes on with
// all that they said: it costs more, and nothing is missing.
const ShortenedLine = "tool_outputs_shortened"

// Shortened is what a ShortenedLine says.
type Shortened struct {
	// Outputs are the short ones. Each takes the place of the result of the same call.
	Outputs []codexapi.Filed `json:"outputs"`
	// Tokens is about how many tokens less the conversation has: to be taken off what the
	// last reply counted, for that had them in it.
	Tokens int64 `json:"tokens"`
}

// ShortenedTo is the line that says that outputs are what the model reads from here on, and
// that this is tokens less.
func ShortenedTo(outputs []codexapi.Item, tokens int64) Item {
	s := Shortened{Outputs: make([]codexapi.Filed, len(outputs)), Tokens: tokens}
	for i, it := range outputs {
		s.Outputs[i] = codexapi.Filed(it)
	}
	return Item{Type: ShortenedLine, Payload: s}
}

// ShortenedIn is what l says, if it is a ShortenedLine that can be gone by: false for one
// with something in it that is no result of a tool. All of them stay as they were then.
func ShortenedIn(l Line) (s Shortened, ok bool) {
	if l.Type != ShortenedLine || json.Unmarshal(l.Payload, &s) != nil || len(s.Outputs) == 0 || s.Tokens < 0 {
		return Shortened{}, false
	}
	if slices.ContainsFunc(s.Outputs, func(it codexapi.Filed) bool { return !codexapi.Item(it).IsToolOutput() || it.CallID == "" }) {
		return Shortened{}, false
	}
	return s, true
}

// Items are the items of Outputs.
func (s Shortened) Items() []codexapi.Item {
	items := make([]codexapi.Item, len(s.Outputs))
	for i, it := range s.Outputs {
		items[i] = codexapi.Item(it)
	}
	return items
}
