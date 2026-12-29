package toolsearch

import (
	"cmp"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Sources are the tools a model has to look for, as it is told of them in the
// conversation: where they come from, a line for each namespace. It is a
// worldstate.Section. Lesson 84.
//
// They were in the description of tool_search (Tool), which is among the first
// things in every request: with another source, or one more tool, the server
// read the whole conversation anew. Here, one that comes or goes is one message
// more, at the end.
//
// Codex tells the model of them all once, and then only which came and which
// went: "Added deferred tool namespaces", "Removed …" (core/src/context/
// world_state/tools.rs). What the model knows by then can be read from no one
// message; so Codex writes it down beside the history. Here each message has
// all of them, and says so: the last one is what the model knows. That is at
// most maxSources bytes each time, about a thousand tokens; the twelve sources
// of examples/shop are 657 bytes.
//
// The words are other people's, in a developer message. They were in the
// tools before, which count for no less. Of each source it is the first line
// (firstLine), and no mark in it ends the message.
type Sources []codexapi.Tool

// Kind is their name (worldstate.Section).
func (Sources) Kind() fragment.Kind { return fragment.Tools }

// Say is all of them, if they are not as the model was told last. That there
// are none is told only to a model that knows of some.
func (s Sources) Say(told []string) string {
	last := ""
	if len(told) > 0 {
		last = told[len(told)-1]
	}
	now := s.body()
	if last == now || last == "" && len(s) == 0 {
		return ""
	}
	return now
}

func (s Sources) body() string {
	list := "None."
	if len(s) > 0 {
		// By name: the same ones in another order are the same.
		list = sources(slices.SortedStableFunc(slices.Values(s), func(a, b codexapi.Tool) int {
			return cmp.Compare(a.Name, b.Name)
		}))
	}
	return "\nMore tools, for tool_search to find, come from (supersedes earlier lists):\n" +
		fragment.Theirs(fragment.Tools, list) + "\n"
}
