package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/toolsearch"
)

// Lesson 65: which tools a turn's requests have, and which the model has
// to look for.
//
// What a search finds goes into the history, as its result, and stays there
// like any other: the tools field, at the head of every request, is the
// same from the first request of the session to the last. So nothing is
// kept beside the history of what was found, and nothing can disagree with
// it: a session resumed, or forked, has the tools its history has; one
// rolled back to before the search has to search again. A tool that was
// found, and then replaced by its host, or taken away, is the one thing the
// history does not know of: the requests have it as it is now (asNow,
// Lesson 67); or, where the history tells of the tools, it is told of that
// too (package declared, Lesson 85).

// DefaultToolSearchFrom is Config.ToolSearchFrom left at 0: how many bytes
// of descriptions it takes for looking them up to be worth it. Below, the
// search costs more than it saves: its own description, 200 or 300 tokens,
// is in every request, a search is one more request, and what it finds has
// to be paid for all the same. Reckoned from requests to gpt-6-luna with
// the tools of examples/shop, at its prices: a session that searches once
// breaks even at about 1,100 tokens of descriptions, which are these many
// bytes of JSON, thirty small tools, or five of a service that explains
// itself at length. One that searches twice does at 1,800, one that needs
// none of them at 300.
//
// Codex had a line too, at 100 tools, and has none since June 2026: every
// tool of an MCP server is looked for, if there is only one, so that all
// sessions work the same way (pull request 29486).
const DefaultToolSearchFrom = 10_000

// withToolSearch splits ts, the caller's own, into the tools a request of a
// turn with the model m has, now, and those the model has to look for,
// later. If there are any, tool_search, last, is among the first, and tells
// of the others, or the conversation does (TellSources). There are none, and
// every tool is in now, if
//
//   - none of ts says it may wait (tools.Deferred), or nothing here could
//     find it (tools.ToolSearch is not among ts);
//   - the model does not know tool_search, or its API does not carry it,
//     unless its scripts are to look for them (only, Lesson 71): that is a
//     call like any other of a script's;
//   - they are too few: Config.ToolSearchFrom.
//
// A tool that tool_choice names is always there (chosen), and, for a model
// that has nothing but scripts to look with, one that no script can call
// (tools.DirectOnly).
//
// It goes by the tools there are and the model: no search and no turn moves
// a tool from one side to the other. The host may, with other tools
// (ReplaceHostTools, Lesson 67).
func (c *Config) withToolSearch(ts []codexapi.Tool, m models.Info, only bool) (now, later []codexapi.Tool) {
	is := func(t codexapi.Tool) bool { return t.Type == codexapi.ToolSearchTool }
	finds := slices.ContainsFunc(ts, is)
	ts = slices.DeleteFunc(ts, is)
	for i, t := range ts {
		if c.chosen(t.Name) || only && t.DirectOnly {
			ts[i].DeferLoading = false
		}
		if only && t.Type == "namespace" {
			ts[i].Tools = slices.Clone(t.Tools)
			for j, fn := range t.Tools {
				ts[i].Tools[j].DeferLoading = fn.DeferLoading && !fn.DirectOnly
			}
		}
	}
	from := c.ToolSearchFrom
	if from == 0 {
		from = DefaultToolSearchFrom
	}
	now, later = toolsearch.Split(ts)
	if !finds || !m.SupportsSearchTool && !only || len(later) == 0 || from < 0 || toolsearch.Size(later) < from {
		return toolsearch.All(ts), nil
	}
	if c.TellSources { // Lesson 84
		return append(now, toolsearch.Finder()), later
	}
	return append(now, toolsearch.Tool(later)), later
}

// loadsView is the history as a request with tools sends it. Without
// tool_search among them it leaves out the searches and what they found:
// the tools that were found are in the request themselves then, and a
// server that does not know the items would refuse every request. It is
// only a view, as searchesView is: the history keeps them, for a model
// that searches.
//
// Left in, they are worse than useless. OpenAI's API takes them, and
// gpt-6-luna, asked twice with tools it had been given that way and no
// tool_search in the request, called none of them, and said the second
// time that it had no such tool.
//
// With tool_search, what was found is as it is now (asNow): later are the
// tools the request leaves out. Lesson 67.
type loadsView struct {
	engine.History
	tools []codexapi.Tool
	later []codexapi.Tool
}

func (v loadsView) ForPrompt() []codexapi.Item {
	items := v.History.ForPrompt()
	if slices.ContainsFunc(v.tools, func(t codexapi.Tool) bool { return t.Type == codexapi.ToolSearchTool }) {
		for i, it := range items {
			items[i] = asNow(it, v.later)
		}
		return items
	}
	return slices.DeleteFunc(items, func(it codexapi.Item) bool {
		return it.Type == "tool_search_call" || it.Type == "tool_search_output"
	})
}
