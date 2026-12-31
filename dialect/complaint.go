package dialect

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

var (
	// "input[2]", "input[7].type", "tools[0].type", "messages[2].tool_calls[0].id": where in
	// the request it is, as OpenAI says it.
	where = regexp.MustCompile(`^(input|tools|messages)\[\d+\](?:\.(.+))?$`)
	// What it says there of a type that it does not know. The types that it does are listed
	// after that, in the same quotes.
	invalidType = regexp.MustCompile(`Invalid value: '([a-z_]+)'`)
	// Ollama's way to say all of it (unmarshalResponsesInputItem, openai/responses.go).
	unknownType = regexp.MustCompile(`input\[\d+\]: unknown input item type: "([a-z_]+)"`)
	// How two more say that an output has no call_id (openai/codex#49173, #45318).
	noCallID = regexp.MustCompile("call_id is required for function_call_output|missing field `call_id`")
)

// Complaint is what of r, which was sent to it, a server has just said that it does not read:
// of the kinds there are, the one it named, and else 0. The next request is written without
// that kind, and no other: OpenAI's server lists the types it does take in the same breath,
// and "configuration_update", which it reads, is not in the list (2027-01-01).
//
// It names a kind only if the server said what it was, in words that are known, and there is
// such a thing in r. Any other 400 may be about anything: the user is to read it. The number of
// the item is no help: a request over a WebSocket may bring only the last few of them (Lesson
// 32), and in Responses Lite the tools go ahead of the rest.
func Complaint(err error, r Request) Set {
	code, param, message := saidIn(err)
	has := func(is func(codexapi.Item) bool) bool { return slices.ContainsFunc(r.Input, is) }
	if typ := UnknownType(err); typ != "" {
		return r.kindOf(typ)
	}
	if noCallID.MatchString(message) {
		return kindIf(has(codexapi.Item.IsContextOutput), LoneOutputs)
	}
	if code == "invalid_encrypted_content" {
		// If it is one that was never sealed, those are enough to leave out: the others the
		// server may well open (session, Lesson 103, leaves out all of them).
		return kindIf(has(func(it codexapi.Item) bool { return unsealed(it) && it.NamedIn(message) }), PlainThoughts)
	}
	m := where.FindStringSubmatch(param)
	if m == nil {
		return 0
	}
	switch field := m[2]; {
	case m[1] == "messages":
		return kindIf(code == "string_above_max_length" && (strings.HasSuffix(field, "].id") || field == "tool_call_id"), LongCallIDs)
	case m[1] != "input":
		return 0
	case field == "namespace":
		return kindIf(code == "unknown_parameter" && has(func(it codexapi.Item) bool { return it.Namespace != "" }), Namespaces)
	case field == "reasoning.effort":
		// One effort of all that there were, and the model of now does not know it: no
		// request goes through any more, on any setting (openai/codex#71436).
		return kindIf(code == "unsupported_value", r.kindOf("configuration_update"))
	case field == "content":
		return kindIf(code == "array_above_max_length" && has(func(it codexapi.Item) bool { return it.Type == "reasoning" && len(it.Content) > 0 }), PlainThoughts)
	case field == "call_id":
		return kindIf(code == "string_above_max_length", LongCallIDs) |
			kindIf(code == "missing_required_parameter" && has(codexapi.Item.IsContextOutput), LoneOutputs)
	case field == "role":
		return kindIf(code == "invalid_value" && strings.Contains(message, "Invalid value: 'developer'") && has(func(it codexapi.Item) bool { return it.Role == "developer" }), DeveloperRole)
	}
	return 0
}

// UnknownType is the type of an item, or a tool, that the server says it does not know; "": it
// says nothing of the kind.
func UnknownType(err error) string {
	code, param, message := saidIn(err)
	if m := unknownType.FindStringSubmatch(message); m != nil {
		return m[1]
	}
	at := where.FindStringSubmatch(param)
	if code != "invalid_value" || at == nil || at[1] == "messages" || at[2] != "" && at[2] != "type" {
		return ""
	}
	if m := invalidType.FindStringSubmatch(message); m != nil {
		return m[1]
	}
	return ""
}

// saidIn is what the server said, if err is its answer.
func saidIn(err error) (code, param, message string) {
	var ae *codexapi.APIError
	var se *codexapi.StreamError
	switch {
	case errors.As(err, &ae):
		return ae.Code, ae.Param, ae.Message
	case errors.As(err, &se):
		return se.Code, se.Param, se.Message
	}
	return "", "", ""
}

func kindIf(yes bool, k Set) Set {
	if yes {
		return k
	}
	return 0
}

// kindOf is the kind that has the type, of an item or a tool, if r has one; 0: there is none, or
// nothing else to write in its place.
func (r Request) kindOf(typ string) Set {
	is := slices.ContainsFunc(r.Input, func(it codexapi.Item) bool { return it.Type == typ }) ||
		slices.ContainsFunc(r.Tools, func(t codexapi.Tool) bool { return t.Type == typ }) ||
		typ == "additional_tools" && r.Lite && !r.Declared // it is put there as the request is made
	return kindIf(is, kindOf(typ))
}

func kindOf(typ string) Set {
	switch typ {
	case "namespace":
		return Namespaces
	case "custom", "custom_tool_call", "custom_tool_call_output":
		return CustomTools
	case "web_search_call":
		return WebSearches
	case codexapi.ToolSearchTool, "tool_search_call", "tool_search_output":
		return ToolSearches
	case "configuration_update":
		return Efforts
	case "additional_tools":
		return ToolLists
	}
	return 0
}
