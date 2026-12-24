package modeltest

import (
	"encoding/json"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 63: the tool the server runs, web_search. The fake searches
// nothing: the script says what the reply has of a search, the item with
// what was looked for, and the answer after it.

// Search is a web_search_call item: the server searched for the queries,
// one search however many they are.
func Search(queries ...string) codexapi.Item {
	return webSearchCall(map[string]any{"type": codexapi.ActionSearch, "query": queries[0], "queries": queries})
}

// OpenPage is a web_search_call item: the server opened the page at url
// for the model to read.
func OpenPage(url string) codexapi.Item {
	return webSearchCall(map[string]any{"type": codexapi.ActionOpenPage, "url": url})
}

func webSearchCall(action map[string]any) codexapi.Item {
	b, err := json.Marshal(action)
	if err != nil {
		panic(err) // strings only
	}
	return codexapi.Item{Type: "web_search_call", ID: nextID("ws"), Status: "completed", Action: b}
}

// SearchError is the error a request ends with whose input has a search of
// the server's, and whose tools do not have the tool: nil for any other.
//
// Not kcodex's own finding: Codex issue 51962, where the compaction of a
// long session, sent without tools, failed so for several people, with
// gpt-6-sol and gpt-6.1-sol, until the search was out of the input, or
// the tool in the tools. It came as an error event after a 200 OK; so the
// fakes send it.
func SearchError(input []codexapi.Item, tools []codexapi.Tool) *codexapi.StreamError {
	searched := slices.ContainsFunc(input, func(it codexapi.Item) bool { return it.Type == "web_search_call" })
	if !searched || slices.ContainsFunc(tools, codexapi.Tool.Hosted) {
		return nil
	}
	return &codexapi.StreamError{Event: "error", Message: "response protection is unavailable"}
}
