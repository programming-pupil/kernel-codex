package declared

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// What no additional_tools item can say goes in messages, a developer's, each
// between marks of its own (package fragment): so it is read back from the
// history as the items are. The words are Codex's
// (prompts/src/model_messages/incremental_tools.rs), and were tried: a tool
// that is gone, and not a word of it, gpt-6-luna called three times of three;
// told, not once in three. It was the same with a whole namespace.
const (
	goneTools  = "The following tools are no longer available. Do not call them:"
	goneSpaces = "The following namespaces are no longer available. Do not call tools in them unless those tools are declared in a later update:"

	saysNow    = "Updated instructions for the {name} namespace:\n"
	saysNoMore = "The {name} namespace no longer has additional instructions."
)

// gone is what to tell a model that had the tools had, and is to have want, of
// those it is to have no more. Of a namespace that has none left it is told the
// name alone.
//
// One that is in exec now is not gone (Lesson 86): a script calls it, and so may
// the model, by itself, as before. Told that the till was gone, and given an exec
// with the till in it, gpt-6-luna said that it could not pay, three times of three.
func gone(had, want *known) []codexapi.Item {
	var tools, spaces []string
	for _, t := range had.tools {
		switch {
		case want.find(t.space, t.Name) != nil, want.manual.Has(codexapi.QualifiedName(t.space, t.Name)):
		case t.space == "", want.has(t.space), want.manual.HasSpace(t.space):
			tools = append(tools, t.spelled())
		case !slices.Contains(spaces, t.space):
			spaces = append(spaces, t.space)
		}
	}
	var out []codexapi.Item
	if len(tools) > 0 {
		out = append(out, list(fragment.RemovedTools, goneTools, tools))
	}
	if len(spaces) > 0 {
		out = append(out, list(fragment.RemovedNamespaces, goneSpaces, spaces))
	}
	return out
}

func list(k fragment.Kind, head string, names []string) codexapi.Item {
	return fragment.New(k, "\n"+head+"\n- "+strings.Join(names, "\n- ")+"\n")
}

// spelled is t's name as Codex writes it in such a list: a plain function is of
// the namespace the item gave it in.
func (t tool) spelled() string {
	switch {
	case t.space != "":
		return t.space + "." + t.Name
	case t.Type == codexapi.ToolSearchTool: // it is in none
		return t.Name
	}
	return codexapi.FunctionsNamespace + "." + t.Name
}

// says is what the namespaces that a model has tools of say of themselves now,
// if it is something else, and not told with a tool of news.
//
// An item cannot give a namespace without a tool in it. Given one it had
// already, for the sake of the words, gpt-6-luna took that for the one to call:
// asked to look an order up, it listed refunds, three times of three. Told in a
// message it did what it was asked, three of three, and for 46 tokens, not 161.
func says(had, want *known, news []tool) []codexapi.Item {
	var out []codexapi.Item
	for _, s := range had.spaces {
		now := fragment.Theirs(fragment.NamespaceSays, want.about(s.name))
		if now == fragment.Theirs(fragment.NamespaceSays, s.about) || !want.has(s.name) ||
			slices.ContainsFunc(news, func(t tool) bool { return t.space == s.name }) {
			continue
		}
		text := strings.ReplaceAll(saysNoMore, "{name}", s.name)
		if now != "" {
			text = strings.ReplaceAll(saysNow, "{name}", s.name) + now
		}
		out = append(out, fragment.New(fragment.NamespaceSays, "\n"+text+"\n"))
	}
	return out
}

// Without is items without what gives the model tools, and what says that they
// changed: for a model, or an API, that has them at the head of the request.
// Codex sends it all to those too, the tools in both places. It is a view: the
// history keeps them, for the model that goes by them.
func Without(items []codexapi.Item) []codexapi.Item {
	return slices.DeleteFunc(slices.Clone(items), func(it codexapi.Item) bool {
		return it.Type == itemType || slices.ContainsFunc(kinds, func(k fragment.Kind) bool {
			for range fragment.Said([]codexapi.Item{it}, k) {
				return true
			}
			return false
		})
	})
}

var kinds = []fragment.Kind{fragment.RemovedTools, fragment.RemovedNamespaces, fragment.NamespaceSays,
	fragment.ExecTools, fragment.RemovedExecTools} // Lesson 86

// Given are the names of all the tools that items gave the model, also of those
// that are gone (codexapi.QualifiedName).
func Given(items []codexapi.Item) []string {
	k := &known{}
	for _, it := range items {
		if it.Type == itemType {
			k.add(given(it), false)
		}
	}
	var out []string
	for _, t := range k.tools {
		out = append(out, codexapi.QualifiedName(t.space, t.Name))
	}
	return out
}

// hear takes up what gone and says told the model, if items do.
func (k *known) hear(items []codexapi.Item) {
	for body := range fragment.Said(items, fragment.RemovedTools) {
		names := listed(body)
		k.drop(func(t tool) bool { return slices.Contains(names, t.spelled()) })
	}
	for body := range fragment.Said(items, fragment.RemovedNamespaces) {
		names := listed(body)
		k.drop(func(t tool) bool { return slices.Contains(names, t.space) })
	}
	for body := range fragment.Said(items, fragment.NamespaceSays) {
		body = strings.TrimPrefix(strings.TrimSuffix(body, "\n"), "\n")
		for _, s := range k.spaces {
			if text, ok := strings.CutPrefix(body, strings.ReplaceAll(saysNow, "{name}", s.name)); ok {
				k.describe(s.name, text)
			} else if body == strings.ReplaceAll(saysNoMore, "{name}", s.name) {
				k.describe(s.name, "")
			}
		}
	}
	k.hearExec(items)
}

// listed are the names in what list says.
func listed(body string) []string {
	var out []string
	for l := range strings.Lines(body) {
		if name, ok := strings.CutPrefix(strings.TrimSuffix(l, "\n"), "- "); ok {
			out = append(out, name)
		}
	}
	return out
}
