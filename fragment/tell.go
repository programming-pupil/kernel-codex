package fragment

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Words are what is said of something that holds until something else is
// said: rules, instructions. Each is what stands between the marks of its
// Kind. Lesson 82; till then the rules of AGENTS.md had this to themselves
// (Lesson 81).
type Words struct {
	// First says it to a model that was told none, "" if there is none now.
	First string
	// Next says it to a model that was told another: all of it, and that what
	// was said before does not hold any more. What the model has read cannot
	// be unread, and two that disagree are both in front of it.
	Next string
	// Gone says that there is none any more, to a model that was told some.
	Gone string
}

// Tell is the message that tells the model of w, as k, after items, which it
// was sent before; false: it knows. What it was told last, the history says,
// and nothing else does; so it is right for a session resumed, forked or taken
// back.
func (w Words) Tell(items []codexapi.Item, k Kind) (codexapi.Item, bool) {
	if now := w.Say(slices.Collect(Said(items, k))); now != "" {
		return New(k, now), true
	}
	return codexapi.Item{}, false
}

// Say is what to say of w to a model that was told told before, oldest first;
// "": nothing, it knows. What it was told last counts, whatever that was: if
// it is none of w's, it is of another, and w takes its place.
func (w Words) Say(told []string) string {
	last := "" // nothing was told
	if len(told) > 0 {
		last = told[len(told)-1]
	}
	holds := last != "" && last != w.Gone
	switch {
	case w.First == "" && !holds, holds && (last == w.First || last == w.Next):
		return ""
	case w.First == "":
		return w.Gone
	case holds:
		return w.Next
	}
	return w.First
}
