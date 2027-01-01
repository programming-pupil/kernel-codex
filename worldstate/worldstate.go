// Package worldstate keeps the model up to date with how things are now:
// which rules hold, where it works, which of its commands still run. Lesson
// 83.
//
// All of it may change while a session goes on, and the model finds out
// about none of it by itself. Each lesson that had such a thing to tell saw
// to it alone (Lessons 80 to 82), and each wrote down the same three rules:
// say all of it to a model that was told none, say what is different once it
// is, and say nothing as long as it is not. They are here once. What is left
// to each thing is what only it can know: its name, and the words.
//
// What the model was told last is not kept anywhere: it is read back from the
// history, which is what the model has in front of it. So the two cannot come
// apart, whatever becomes of the history: a session resumed, forked, taken
// back to before a change, its start cut off to make room. Whoever keeps a
// record beside it has to do to the record what is done to the history, each
// time, and gets a model that was never told if they once do not. Codex keeps
// one (WorldStateSnapshot, core/src/context/world_state/mod.rs), written to
// the session's file in lines of its own, and has a rule for each way it can
// be wrong: matches_legacy_fragment for what the history has and the record
// does not, has_retained_fragment_matcher for what the record has and the
// history does not any more, invalidate_section for what a new process must not
// take from the record of the last one.
//
// It asks one thing of each Section: that what it says can be read back. One
// that is told nothing at first, because all is as the model would think, or
// only what was added, has to find another way.
package worldstate

import (
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Section is one thing the model has to know as it is now. A value of it is
// how that is now.
type Section interface {
	// Kind is its name; and, by the name's fragment.Spec, in whose voice it
	// is told, and between which marks. No two Sections have the same: each
	// would take the other's words for its own, find them wrong, and say so
	// before every request.
	Kind() fragment.Kind
	// Say is what to tell of it a model that was told told before, oldest
	// first: what stood between the marks each time (fragment.Told). "": nothing, for it
	// knows. Something that was told and cannot be made out, by a kcodex of
	// another version, say, was told all the same: what is said now has to
	// take its place.
	Say(told []string) string
}

// Tell is what to tell a model that was sent items, for it to know how all of
// world is now: a message for each Section it does not know of, or not as it
// is, in the order they are given. None: it is up to date. nil Sections are
// left out.
//
// The order is what counts when several change at once, and is always the
// same: of two that disagree, in the same voice, the model goes by the later.
func Tell(items []codexapi.Item, world ...Section) []codexapi.Item {
	var out []codexapi.Item
	var kinds []fragment.Kind
	for _, s := range world {
		if s == nil {
			continue
		}
		k := s.Kind()
		if slices.Contains(kinds, k) {
			panic(fmt.Sprintf("worldstate: two sections are %s", k))
		}
		kinds = append(kinds, k)
		body := s.Say(slices.Collect(fragment.Told(items, k)))
		if l, ok := s.(later); ok {
			body = l.again(items, out, body)
		}
		if body != "" {
			out = append(out, fragment.New(k, body))
		}
	}
	return out
}

// One is Tell for one Section.
func One(items []codexapi.Item, s Section) (codexapi.Item, bool) {
	if out := Tell(items, s); len(out) > 0 {
		return out[0], true
	}
	return codexapi.Item{}, false
}

// Standing is a text that holds till another takes its place, told as k: an
// instruction somebody added.
func Standing(k fragment.Kind, w fragment.Words) Section { return standing{k, w} }

type standing struct {
	kind fragment.Kind
	fragment.Words
}

func (s standing) Kind() fragment.Kind { return s.kind }

// Over is Standing for what is to win over what is said as base, in the same
// voice: once base was said after it, it is said again. Of two developer
// messages that disagree the model goes by the later one (fragment.ForUser),
// and new instructions are later than what the user added to the old ones as
// the session began. gpt-6-luna was to add a function with a comment; the
// user's developer_instructions wanted it in English, and the new model's
// instructions, said last, in the language of the user. Of the two times that
// it came to write one, it was in Chinese once. Lesson 84.
//
// Codex does not say them again.
func Over(base, k fragment.Kind, w fragment.Words) Section { return over{standing{k, w}, base} }

type over struct {
	standing
	base fragment.Kind
}

// again is s.Next to a model that knows of s, if base was said since: "" if there
// is none of s, which the model knows too.
func (s over) again(items, out []codexapi.Item, body string) string {
	if body != "" || !since(items, out, s.base, s.kind) {
		return body
	}
	return s.Next
}

// later is a Section that is to be said after another. Tell asks it what to say to a
// model that was sent items, and is about to be told out, where body is what Say has.
type later interface {
	again(items, out []codexapi.Item, body string) string
}

// since says whether base was said after k was, or is about to be.
func since(items, out []codexapi.Item, base, k fragment.Kind) bool {
	return fragment.Last(out, base) >= 0 || fragment.Last(items, base) > fragment.Last(items, k)
}

// After is s for what is to win over what is said as base, as Over is, where Say may have
// only what was added: once base was said after it, whole is said in the place of that.
// Lesson 113.
func After(base fragment.Kind, s Section, whole string) Section { return after{s, base, whole} }

type after struct {
	Section
	base  fragment.Kind
	whole string
}

func (s after) again(items, out []codexapi.Item, body string) string {
	if fragment.Last(items, s.Kind()) < 0 || !since(items, out, s.base, s.Kind()) {
		return body
	}
	return s.whole
}

// Instructions are what the model goes by, w, after items: those of the model
// the session is on now, say. Lesson 84.
//
// Which model the session was on before is not in the history, and the message
// that brings other instructions does not say it either. It is not what counts.
// What counts is which instructions the model has in front of it, and those are
// there: the last that came to take the place of others, or else the first
// message, which has no marks, and is not told here.
func Instructions(items []codexapi.Item, w fragment.Words) Section {
	return instructions{standing{fragment.ModelInstructions, w}, fragment.Began(items)}
}

type instructions struct {
	standing
	began string
}

func (s instructions) Say(told []string) string {
	if s.began != "" {
		told = append([]string{fragment.ForModel(s.began).First}, told...)
	}
	return s.standing.Say(told)
}
