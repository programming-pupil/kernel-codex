package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 63: the web_search tool, which the server runs. The session has
// nothing to run and nothing to answer: it says in each request that the
// model may search, and keeps the item that says it did, like any other
// of the reply. What was found is not in the item: the server has it for
// that reply alone, and the model tells what it needs of it in its answer.
//
// What is left to do is for the day the history is sent where there is no
// such tool: the session goes on with web_search disabled, or with another
// server. Neither the history nor the user did anything wrong, and every
// request would fail.

// withSearch is ts, the caller's own, with one way to search the web, if
// the model may search. For a model asked over Responses Lite (Lesson 25)
// it is web.run, which is among ts already: the server has no tools of its
// own there (Lesson 64). For any other it is web_search as c.WebSearch has
// it, last, so that turning it on or off changes no tool before it, and
// web.run is left out: gpt-5.5 was reported to refuse every request that
// declares it (Codex issue 28168). Codex chooses the same way
// (standalone_web_search_enabled, core/src/tools/spec_plan.rs).
//
// A call to the one left out still runs, as with oneQuestionTool: the
// history may hold such calls, from before the model was switched.
func (c *Config) withSearch(ts []codexapi.Tool, lite bool) []codexapi.Tool {
	if lite && c.Searcher != nil && c.WebSearch.On() {
		return ts
	}
	ts = withoutWebRun(ts)
	if t, ok := c.WebSearch.Tool(); ok {
		return append(ts, t)
	}
	return ts
}

// withoutWebRun is ts, the caller's own, without web.run; what else is in
// its namespace stays.
func withoutWebRun(ts []codexapi.Tool) []codexapi.Tool {
	for i, t := range ts {
		if t.Type == "namespace" && t.Name == tools.WebNamespace {
			ts[i].Tools = slices.DeleteFunc(slices.Clone(t.Tools), func(fn codexapi.Tool) bool { return tools.IsWebRun(t.Name, fn.Name) })
		}
	}
	return slices.DeleteFunc(ts, func(t codexapi.Tool) bool { return t.Type == "namespace" && len(t.Tools) == 0 })
}

// searchesView is the history as a request with tools sends it. Without
// web_search among them, it leaves out the searches the server made:
// OpenAI's API was seen to end a request that has one, and not the tool,
// with an error (Codex issue 51962), and other servers do not know the
// item at all (issue 24612). It is only a view, as updatesView is: the
// history keeps them, for when the tool is back.
//
// The answer that came of a search stays, its links with it. What the
// model no longer knows is that it searched; it does not have the pages
// either way. Codex sends the searches, whatever the tools: the two issues
// are open.
type searchesView struct {
	engine.History
	tools []codexapi.Tool
}

func (v searchesView) ForPrompt() []codexapi.Item {
	items := v.History.ForPrompt()
	if slices.ContainsFunc(v.tools, codexapi.Tool.Hosted) {
		return items
	}
	return slices.DeleteFunc(items, func(it codexapi.Item) bool { return it.Type == "web_search_call" })
}
