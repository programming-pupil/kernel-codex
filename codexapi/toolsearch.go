package codexapi

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Lesson 65: tools the model has to look for. With a hundred tools in the
// request's tools field, every request pays for a hundred descriptions, and
// the model uses three of them. Adding a tool to the field once it is
// wanted costs more still: the field is ahead of the whole conversation,
// and what the server cached of it is lost. So the API has a tool to search
// for tools, tool_search, and a place for what is found that is not at the
// head: the history. The program searches ("execution": "client") and
// answers the call with the descriptions; the model reads them there, at
// the end of what is cached, and calls the tools as if they had always been
// in the field.
//
// Three things on the wire: the tool, {"type":"tool_search",…}; the call,
// a "tool_search_call" item, whose arguments are a JSON object and not a
// string that holds one; the answer, a "tool_search_output" item, which has
// tools where others have output, each with "defer_loading": true.
//
// The API can search by itself too ("execution": "server"), among tools
// sent with the request. kcodex does not have it do so, nor does Codex.

// ToolSearchTool is the type of the tool, and its name in kcodex's lists:
// neither the tool nor its calls have a name on the wire.
const ToolSearchTool = "tool_search"

// ToolSearch returns the tool the model searches for tools with, the
// program doing the search. parameters is the JSON Schema of what the
// model gives: the program's to say. Codex's ToolSpec::ToolSearch
// (tools/src/tool_spec.rs).
func ToolSearch(description string, parameters json.RawMessage) Tool {
	return Tool{Type: ToolSearchTool, Name: ToolSearchTool, Description: description, Parameters: parameters}
}

func (t Tool) marshalToolSearch() ([]byte, error) {
	return json.Marshal(struct {
		Type        string          `json:"type"`
		Execution   string          `json:"execution"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	}{t.Type, "client", t.Description, t.Parameters})
}

// serverSearch says whether it is of a search the server ran by itself,
// the call or what was found: nothing of the program's to answer.
func (it Item) serverSearch() bool { return it.Execution == "server" }

// marshalToolSearchCall writes the call with its arguments as they came, a
// JSON object. What is no JSON, from a file someone wrote say, goes as {}:
// the search was answered long ago, and one bad item would have the server
// refuse every request of the session.
func (it Item) marshalToolSearchCall() ([]byte, error) {
	type plain Item
	arguments := json.RawMessage(it.Arguments)
	if !json.Valid(arguments) {
		arguments = json.RawMessage("{}")
	}
	return json.Marshal(struct {
		plain
		Arguments json.RawMessage `json:"arguments"`
	}{plain(it), arguments})
}

// LoadedTools are the tools a "tool_search_output" item gives the model,
// as they went: functions, and namespaces of functions. nil for another
// item, or if there is none.
func (it Item) LoadedTools() []Tool {
	if it.Type != "tool_search_output" {
		return nil
	}
	var ts []Tool
	if json.Unmarshal(it.Tools, &ts) != nil {
		return nil
	}
	return ts
}

// WithLoadedTools is it, a "tool_search_output" item, with ts for the tools
// it gives the model. Lesson 67.
func (it Item) WithLoadedTools(ts []Tool) Item {
	return toolSearchOutput(it, Result{Tools: ts})
}

// toolSearchOutput answers call, a tool_search_call, with the tools of r.
// The item has no place for words: r's Text, "aborted" or an error, is for
// whoever watches, and the model reads that nothing was found. Codex
// answers a search that failed, and one that was stopped, the same way
// (failure_response in core/src/tools/parallel.rs).
func toolSearchOutput(call Item, r Result) Item {
	tools := make([]Tool, len(r.Tools)) // [], not null, when there is none
	for i, t := range r.Tools {
		tools[i] = t.deferred()
	}
	raw, err := json.Marshal(tools)
	if err != nil {
		// a schema that is no JSON, which a Registry does not take
		raw = json.RawMessage("[]")
	}
	return Item{Type: "tool_search_output", CallID: call.CallID, Execution: "client", Status: "completed", Tools: raw}
}

// deferred is t as a search gives it to the model: marked defer_loading,
// each function of a namespace, for a namespace itself has no such field.
func (t Tool) deferred() Tool {
	if t.Type != "namespace" {
		t.DeferLoading = true
		return t
	}
	t.Tools = slices.Clone(t.Tools)
	for i := range t.Tools {
		t.Tools[i].DeferLoading = true
	}
	return t
}

// MayWait says whether t, or a function in it, is one the model may have
// to look for (DeferLoading).
func (t Tool) MayWait() bool {
	return t.DeferLoading || slices.ContainsFunc(t.Tools, func(fn Tool) bool { return fn.DeferLoading })
}

// foundTools says for a person which tools r gives.
func (r Result) foundTools() string {
	var names []string
	for _, t := range r.Tools {
		names = append(names, t.QualifiedNames()...)
	}
	switch len(names) {
	case 0:
		return "no tools"
	case 1:
		return "1 tool: " + names[0]
	}
	return fmt.Sprintf("%d tools: %s", len(names), strings.Join(names, ", "))
}
