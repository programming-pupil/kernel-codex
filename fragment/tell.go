package fragment

import "github.com/programming-pupil/kernel-codex/codexapi"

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
	last := "" // nothing was told
	for body := range Said(items, k) {
		last = body
	}
	told := last != "" && last != w.Gone
	var now string
	switch {
	case w.First == "" && !told, told && (last == w.First || last == w.Next):
		return codexapi.Item{}, false
	case w.First == "":
		now = w.Gone
	case told:
		now = w.Next
	default:
		now = w.First
	}
	return New(k, now), true
}
