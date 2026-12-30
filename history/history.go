// Package history keeps a conversation: every item sent to the model or
// written by it, oldest first. It is kcodex's counterpart of Codex's
// ContextManager (core/src/context_manager/history.rs): each turn's items
// are recorded there, and every request gets all of them.
package history

import (
	"bytes"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// History is a conversation that only grows at the end, but for the one time
// all of it gives way to a shorter one (Replace). Record appends; nothing
// changes or removes an item by itself once it is recorded. Editing an item
// changes the prefix of everything after it: the server reuses less of its
// prompt cache, and from GPT-6.2 on it drops the reasoning items that come
// after the edit (prefix_mismatch). A change goes at the end, as a new item.
//
// A History is not safe for concurrent use; a later lesson adds the lock.
type History struct {
	items []codexapi.Item
}

// Record appends items as they are: a user message, a reply's output items
// in the order they came, the results of its function calls.
func (h *History) Record(items ...codexapi.Item) {
	for _, it := range items {
		h.items = append(h.items, clone(it))
	}
}

// Replace puts items in the place of the whole conversation: a summary of it,
// say, and what goes with it. The server has none of it in its cache then, but
// for a start that is the same, and that is paid for once: it is not done for
// one item, but for all that can go. Lesson 95.
func (h *History) Replace(items ...codexapi.Item) {
	h.items = nil // not [:0]: the old one would stay in memory behind it
	h.Record(items...)
}

// ForPrompt returns the whole conversation for the next request: every item
// recorded, in order. The caller gets its own copy, so whatever it does to
// the copy cannot change the history. Codex hands a clone to its
// for_prompt the same way.
func (h *History) ForPrompt() []codexapi.Item {
	out := make([]codexapi.Item, len(h.items))
	for i, it := range h.items {
		out[i] = clone(it)
	}
	return out
}

// Len returns the number of items recorded.
func (h *History) Len() int { return len(h.items) }

// clone copies an item together with the slices inside it, so that no one
// else can reach into the history through them.
func clone(it codexapi.Item) codexapi.Item {
	it.Content = cloneParts(it.Content)
	it.Notes = slices.Clone(it.Notes) // Lesson 87
	it.Summary = cloneParts(it.Summary)
	it.OutputParts = cloneParts(it.OutputParts) // Lesson 59
	it.Action = bytes.Clone(it.Action)          // Lesson 63
	return it
}

func cloneParts(parts []codexapi.ContentPart) []codexapi.ContentPart {
	parts = slices.Clone(parts)
	for i := range parts {
		parts[i].Annotations = bytes.Clone(parts[i].Annotations)
		parts[i].Logprobs = bytes.Clone(parts[i].Logprobs)
	}
	return parts
}
