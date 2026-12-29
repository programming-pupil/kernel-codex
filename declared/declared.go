// Package declared works out what to tell a model of its tools: which it was
// given, in the conversation, and what is to be said now that they are others.
// Lesson 85.
//
// The tools are the first thing in a request. One more, and the server reads
// the whole conversation anew: with 20 tools and a short conversation, 0 of
// 3,161 tokens came out of its cache. So a session that can (Responses Lite)
// has its tools in the history, where its first turn put them, and says at the
// end what has changed: an additional_tools item with the tools that are new, or
// others. Of the same request, 3,078 tokens of 3,271 were in the cache.
//
// What a model has is all it was given, of each name the last: so this package
// reads it, from the history alone, as package worldstate reads the rest. Codex
// keeps a hash of each tool beside its history, and a rule for each way that
// the two come apart (core/src/context/world_state/top_level_tools.rs).
package declared

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

const itemType = "additional_tools"

// Any says whether items give the model tools: the history of a session that
// has them there, then, and not at the head of its requests. A list of none is
// one too.
func Any(items []codexapi.Item) bool {
	return slices.ContainsFunc(items, func(it codexapi.Item) bool { return it.Type == itemType })
}

// Update is what to tell a model that was sent items, for it to have the tools
// now: nothing, if it has. Those the server runs are not told of: they stay in
// the request's tools field.
//
// What is told is short. A tool that is as it was is not told of, wherever in
// the list it is; of a namespace, only the tools that are new, or others: the
// model keeps the rest. gpt-6-luna was given one tool more of a namespace, and
// then needed one it had: it called it, three times of three. Codex says so
// each time ("Previously declared tools remain available…"). Nine tries without
// that sentence went right, and so did five with it: it is left out.
func Update(items []codexapi.Item, now []codexapi.Tool) []codexapi.Item {
	has := after(items)
	var news []tool
	for _, t := range flat(now) {
		if t.Hosted() {
			continue
		}
		if had := has.find(t.space, t.Name); had == nil || !had.same(t) {
			news = append(news, t)
		}
	}
	if len(news) == 0 && Any(items) {
		return nil
	}
	return []codexapi.Item{give(news)}
}

// tool is one tool, and where it is.
type tool struct {
	space string // its namespace, "" for none: a plain function, tool_search
	about string // what the namespace says of itself
	codexapi.Tool
}

// flat are the tools of ts, each by itself.
func flat(ts []codexapi.Tool) []tool {
	var out []tool
	for _, t := range ts {
		if t.Type != "namespace" {
			out = append(out, tool{Tool: t})
			continue
		}
		space := t.Name
		if space == codexapi.FunctionsNamespace {
			space = ""
		}
		for _, fn := range t.Tools {
			out = append(out, tool{space: space, about: t.Description, Tool: fn})
		}
	}
	return out
}

// same says whether t and u tell the model the same.
func (t tool) same(u tool) bool {
	a, err := json.Marshal(t.Tool)
	b, err2 := json.Marshal(u.Tool)
	return err == nil && err2 == nil && bytes.Equal(a, b)
}

// give is the item that gives the model ts.
func give(ts []tool) codexapi.Item {
	var out []codexapi.Tool
	for _, t := range ts {
		if t.space == "" {
			out = append(out, t.Tool)
			continue
		}
		i := slices.IndexFunc(out, func(o codexapi.Tool) bool { return o.Type == "namespace" && o.Name == t.space })
		if i < 0 {
			i = len(out)
			out = append(out, codexapi.NamespaceTool(t.space, t.about))
		}
		out[i].Tools = append(out[i].Tools, t.Tool)
	}
	it, err := codexapi.AdditionalTools(out)
	if err != nil {
		// a schema that is no JSON, which a Registry does not take
		return codexapi.Item{Type: itemType, Role: "developer", Tools: json.RawMessage("[]")}
	}
	return it
}

// known are the tools a model has, in the order it got them.
type known struct{ tools []tool }

// after is what a model has that was sent items.
func after(items []codexapi.Item) *known {
	k := &known{}
	for _, it := range items {
		if it.Type != itemType {
			continue
		}
		var ts []codexapi.Tool
		if json.Unmarshal(it.Tools, &ts) == nil { // else nothing of kcodex's
			k.add(ts)
		}
	}
	return k
}

func (k *known) add(ts []codexapi.Tool) {
	for _, t := range flat(ts) {
		if had := k.find(t.space, t.Name); had != nil {
			*had = t
			continue
		}
		k.tools = append(k.tools, t)
	}
}

func (k *known) find(space, name string) *tool {
	i := slices.IndexFunc(k.tools, func(t tool) bool { return t.space == space && t.Name == name })
	if i < 0 {
		return nil
	}
	return &k.tools[i]
}
