// Package inputview shows the input of a request to a person: what the model
// is given to read, item by item. The snapshots of the tests are made with it
// (Lesson 17, model/modeltest); it is a package of its own so that kcodex can
// show a request the same way (Lesson 76).
package inputview

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Item is it as text: whose it is, or what, and what it says, on as many
// lines as it has. calls numbers the call ids, in order of first sight, as
// <CALL 1>; nil leaves them as they are, for comparing.
func Item(it codexapi.Item, calls map[string]int) string {
	call := it.CallID
	if calls != nil && call != "" {
		if _, ok := calls[call]; !ok {
			calls[call] = len(calls) + 1
		}
		call = fmt.Sprintf("<CALL %d>", calls[call])
	}
	switch it.Type {
	case "message":
		who := it.Role
		if it.Phase != "" {
			who += "/" + it.Phase
		}
		var text []string
		for _, c := range it.Content {
			if c.Type == "input_image" { // Lesson 60
				c.Text = "[image]"
			}
			text = append(text, c.Text)
		}
		return who + ": " + strings.Join(text, "")
	case "reasoning":
		var text []string
		for _, s := range it.Summary {
			text = append(text, s.Text)
		}
		out := "reasoning"
		if len(text) > 0 {
			out += ": " + strings.Join(text, " ")
		}
		if it.EncryptedContent != "" {
			out += " <ENCRYPTED>"
		}
		return out
	case "function_call":
		return fmt.Sprintf("function_call %s %s %s", call, it.Name, it.Arguments)
	case "custom_tool_call": // Lesson 56: the input on lines of its own, as it is
		return fmt.Sprintf("custom_tool_call %s %s:\n%s", call, it.Name, strings.TrimRight(it.Input, "\n"))
	case "tool_search_call": // Lesson 65
		return fmt.Sprintf("tool_search_call %s %s", call, it.Arguments)
	case "function_call_output", "custom_tool_call_output", "tool_search_output":
		if it.IsContextOutput() { // Lesson 82
			call = it.QualifiedName() + ", no call"
		}
		return fmt.Sprintf("%s %s: %s", it.Type, call, strings.TrimRight(it.Result().String(), "\n"))
	case "additional_tools": // Lesson 25
		ns, err := it.Namespaces()
		if err != nil {
			return "additional_tools: " + string(it.Tools)
		}
		var groups []string
		for _, n := range ns {
			if n.Type == codexapi.ToolSearchTool { // Lesson 65: beside the namespaces, not one
				groups = append(groups, n.Name)
				continue
			}
			var names []string
			for _, tool := range n.Tools {
				names = append(names, tool.Name)
			}
			groups = append(groups, n.Name+" ["+strings.Join(names, ", ")+"]")
		}
		return "additional_tools: " + strings.Join(groups, " ")
	case "compaction", "context_compaction": // Lesson 102
		return fmt.Sprintf("%s <ENCRYPTED, %d characters>", it.Type, len(it.EncryptedContent))
	case "web_search_call": // Lesson 63
		return "web_search_call: " + websearch.Describe(it)
	}
	return it.Type
}

// Clip is s, cut after width characters.
func Clip(s string, width int) string {
	if r := []rune(s); len(r) > width {
		return string(r[:width]) + "…"
	}
	return s
}
