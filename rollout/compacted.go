package rollout

import (
	"encoding/json"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 95: the conversation got long, and a shorter one took its place. What
// was said before stays in the file, line for line: a file only grows. One line
// says what the model reads from there on, all of it, so that whoever goes on
// from the file needs nothing of before it to know that.
//
// All in one line, for a line is written whole or not at all. A process that
// dies as it writes leaves half a line, which nobody reads (Load), and the
// conversation goes on as it was before: longer than it need be, and nothing
// gone. Were the items lines of their own, with one that says "from here on",
// it could end up with half of the short one.

// CompactedLine is the conversation replaced: Compacted. Codex's
// RolloutItem::Compacted, with the same payload, less what kcodex does not have.
// A kcodex from before Lesson 95 skips it, as it does every line it does not
// know, and goes on with the long conversation: it costs more, and is all there.
const CompactedLine = "compacted"

// Compacted is what a CompactedLine says.
type Compacted struct {
	// Message is the summary, as the model wrote it: for people. The model
	// reads it where it is in Replacement.
	Message string `json:"message"`
	// Replacement is the conversation from here on: every item.
	Replacement []codexapi.Filed `json:"replacement_history"`
	// Window counts how often that was done, this time too: 1 the first time.
	Window int64 `json:"window_number"`
	// Dropped is how many messages of the user's are in Replacement no more:
	// those that did not fit this time, and each time before. What was dropped
	// the last time is not among the items of this one, so nobody could count
	// it but from here. Codex does not say.
	Dropped int `json:"dropped_user_messages,omitempty"`
}

// Replaced is the line that says that items are the conversation from here on.
func Replaced(summary string, items []codexapi.Item, window int64, dropped int) Item {
	c := Compacted{Message: summary, Replacement: make([]codexapi.Filed, len(items)), Window: window, Dropped: dropped}
	for i, it := range items {
		c.Replacement[i] = codexapi.Filed(it)
	}
	return Item{Type: CompactedLine, Payload: c}
}

// CompactedIn is what l says, if it is a CompactedLine that can be gone on from:
// false for one without a conversation, or with something in it that is no item.
// To go on with the long conversation costs tokens; to go on with none, or with
// a part of one, loses what was said. (Codex takes a line without the items, from
// a version of long ago, and builds them from the message.)
func CompactedIn(l Line) (c Compacted, ok bool) {
	if l.Type != CompactedLine || json.Unmarshal(l.Payload, &c) != nil || len(c.Replacement) == 0 {
		return Compacted{}, false
	}
	for _, it := range c.Replacement {
		if it.Type == "" {
			return Compacted{}, false
		}
	}
	return c, true
}

// Items are the items of Replacement.
func (c Compacted) Items() []codexapi.Item {
	items := make([]codexapi.Item, len(c.Replacement))
	for i, it := range c.Replacement {
		items[i] = codexapi.Item(it)
	}
	return items
}
