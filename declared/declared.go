// Package declared works out what to tell a model of its tools: which it was
// given, in the conversation, and what is to be said now that they are others.
// Lesson 85.
//
// The tools are the first thing in a request. One more, and the server reads
// the whole conversation anew: with 20 tools and a short conversation, 0 of
// 3,161 tokens came out of its cache. So a session that can (Responses Lite)
// has its tools in the history, where its first turn put them, and says at the
// end what has changed: an additional_tools item with the tools that are new, or
// others, and for those that are gone a message. Of the same request, 3,078
// tokens of 3,271 were in the cache.
//
// An item gives a model tools, and nothing takes one back: the server knows it
// to the end of the conversation, and only the model can leave it alone. So what
// a model has is all it was given, of each name the last, less what it was told
// is gone. This package reads it, from the history alone, as package worldstate
// reads the rest. Codex keeps a hash of each tool beside its history, and a rule
// for each way that the two come apart
// (core/src/context/world_state/top_level_tools.rs).
package declared

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/manual"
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
// later are the tools it has to look for (tool_search). It is not told of them
// here, but for those it has: what a search found, or was among now before. If
// one of those is another by now, it is given as it is; if it is in neither, it
// is gone, as any other. One that only went from now to later is left at that:
// the model has it, and may go on calling it. Codex said that such a one is no
// longer available, till its pull request 67030: models that were told so did
// not dare to call it once they had found it.
//
// What is told is short. A tool that is as it was is not told of, wherever in
// the list it is; of a namespace, only the tools that are new, or others: the
// model keeps the rest. gpt-6-luna was given one tool more of a namespace, and
// then needed one it had: it called it, three times of three. Codex says so
// each time ("Previously declared tools remain available…"). Nine tries without
// that sentence went right, and so did five with it: it is left out.
//
// Of the tools that exec tells of only the pieces are told that changed (exec.go,
// Lesson 86).
func Update(items []codexapi.Item, now, later []codexapi.Tool) []codexapi.Item {
	return update(items, now, later, true)
}

// UpdateWhole is Update for a model that is to have exec anew, all it says, once
// a piece of it is another.
func UpdateWhole(items []codexapi.Item, now, later []codexapi.Tool) []codexapi.Item {
	return update(items, now, later, false)
}

func update(items []codexapi.Item, now, later []codexapi.Tool, pieces bool) []codexapi.Item {
	had := after(items)
	want := &known{}
	want.add(slices.DeleteFunc(slices.Clone(now), codexapi.Tool.Hosted), false)
	want.add(later, true)
	searches := want.find("", codexapi.ToolSearchTool) != nil
	var news []tool
	var inExec []codexapi.Item
	for _, t := range want.tools {
		was := had.find(t.space, t.Name)
		if was != nil && t.Manual != nil { // Lesson 86
			said, ok := had.pieces(*was, t)
			if !ok || len(said) > 0 && !pieces {
				news = append(news, t)
				continue
			}
			inExec = said
			continue
		}
		switch {
		case was == nil && t.search: // it has to look for it
		case was == nil, !was.same(t):
			news = append(news, t)
		case was.search && !searches:
			// Without tool_search, what a search found does not count:
			// gpt-6-luna called none of it (loadsView, package session).
			news = append(news, t)
		}
	}
	var out []codexapi.Item
	if len(news) > 0 || !Any(items) {
		out = append(out, give(news))
	}
	return slices.Concat(out, inExec, says(had, want, news), gone(had, want))
}

// tool is one tool, and where it is.
type tool struct {
	space string // its namespace, "" for none: a plain function, tool_search
	about string // what the namespace says of itself
	codexapi.Tool
	search bool // it comes by tool_search, and in no other way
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

// same says whether t and u tell the model the same. That it had to look for one
// of them (DeferLoading) is not part of that.
func (t tool) same(u tool) bool {
	t.DeferLoading, u.DeferLoading = false, false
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

// given are the tools that it gives; none, if they are nothing kcodex wrote.
func given(it codexapi.Item) []codexapi.Tool {
	var ts []codexapi.Tool
	if json.Unmarshal(it.Tools, &ts) != nil {
		return nil
	}
	return ts
}

// known are the tools a model has, in the order it got them.
type known struct {
	tools  []tool
	spaces []space // those with a tool among them
	// manual is what exec said of its tools, and what was told of them since; nil
	// if there was no exec, or it is not one that tells of them all. Lesson 86.
	manual *manual.Manual
}

// space is a namespace, and what it says of itself.
type space struct{ name, about string }

// after is what a model has that was sent items.
func after(items []codexapi.Item) *known {
	k := &known{}
	for i, it := range items {
		switch it.Type {
		case itemType:
			k.add(given(it), false)
		case "tool_search_output":
			k.add(it.LoadedTools(), true)
		default:
			k.hear(items[i : i+1]) // what says.go says
		}
	}
	return k
}

// add takes up ts, which come by a search, or not.
func (k *known) add(ts []codexapi.Tool, search bool) {
	for _, t := range flat(ts) {
		t.search = search
		if t.space != "" {
			k.describe(t.space, t.about)
		}
		if t.space == "" && t.Name == manual.Exec {
			if k.manual = t.Manual; k.manual == nil { // it is from the history
				k.manual, _ = manual.Read(inMarks(t.Description))
			}
		}
		if had := k.find(t.space, t.Name); had != nil {
			t.search = search && had.search // it was given, and is found besides
			*had = t
			continue
		}
		k.tools = append(k.tools, t)
	}
}

// describe notes that the namespace name says about of itself.
func (k *known) describe(name, about string) {
	if i := slices.IndexFunc(k.spaces, func(s space) bool { return s.name == name }); i >= 0 {
		k.spaces[i].about = about
		return
	}
	k.spaces = append(k.spaces, space{name, about})
}

// about is what the namespace name says of itself.
func (k *known) about(name string) string {
	i := slices.IndexFunc(k.spaces, func(s space) bool { return s.name == name })
	if i < 0 {
		return ""
	}
	return k.spaces[i].about
}

// drop takes away the tools that are gone, and with its last one a namespace.
func (k *known) drop(gone func(tool) bool) {
	k.tools = slices.DeleteFunc(k.tools, gone)
	k.spaces = slices.DeleteFunc(k.spaces, func(s space) bool { return !k.has(s.name) })
}

// has says whether there is a tool of the namespace name.
func (k *known) has(name string) bool {
	return slices.ContainsFunc(k.tools, func(t tool) bool { return t.space == name })
}

func (k *known) find(space, name string) *tool {
	i := slices.IndexFunc(k.tools, func(t tool) bool { return t.space == space && t.Name == name })
	if i < 0 {
		return nil
	}
	return &k.tools[i]
}
