package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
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

// withSearch is ts, the caller's own, with web_search as c.WebSearch has
// it, if the model may search: last, so that turning it on or off changes
// no tool before it.
func (c *Config) withSearch(ts []codexapi.Tool) []codexapi.Tool {
	if t, ok := c.WebSearch.Tool(); ok {
		return append(ts, t)
	}
	return ts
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
