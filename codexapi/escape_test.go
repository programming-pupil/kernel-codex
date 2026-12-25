package codexapi

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// Lesson 76: an item leaves <, > and & to whoever writes the whole. The body
// of a request has them escaped, as it always had; a session's file, and
// what a person is shown, as they are.
func TestItemEscapes(t *testing.T) {
	tools, err := AdditionalTools([]Tool{{Type: "function", Name: "f", Description: "a<b & c", Parameters: json.RawMessage(`{"type":"object"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	call := Item{Type: "function_call", CallID: "call_1", Name: "f", Arguments: `{"x":"a<b & c"}`}
	custom := Item{Type: "custom_tool_call", CallID: "call_2", Name: "g", Input: "a<b & c"}
	search := Item{Type: "tool_search_call", CallID: "call_3", Arguments: `{"query":"a<b & c"}`}
	for _, it := range []Item{UserMessage("a<b & c"), tools, call, custom, search, ToolOutput(call, "a<b & c"),
		{Type: "reasoning", Summary: []ContentPart{{Type: "summary_text", Text: "a<b & c"}}}} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(it); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), "a<b & c") {
			t.Errorf("%s: %s", it.Type, b.String())
		}
		body, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), `a\u003cb \u0026 c`) {
			t.Errorf("%s in a request: %s", it.Type, body)
		}
	}
}
