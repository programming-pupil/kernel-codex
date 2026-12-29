package session

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 82: what others add to the instructions, for the whole session.

// tell is the message, if any, that tells the model of w, as k, after items.
func tell(items []codexapi.Item, k fragment.Kind, w fragment.Words) []codexapi.Item {
	if it, ok := w.Tell(items, k); ok {
		return []codexapi.Item{it}
	}
	return nil
}
