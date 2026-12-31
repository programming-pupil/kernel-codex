package dialect_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	. "github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestComplaint: which kind a server names. OpenAI's words are those of a real reply
// (2027-01-01), Ollama's those of its source and of openai/codex#24612; the two about call_id
// are from #45318 and #49173, the one about effort from #71436.
func TestComplaint(t *testing.T) {
	custom := modeltest.CustomCall("c1", "exec", "x")
	r := Request{Tools: []codexapi.Tool{refund, patch, codexapi.ToolSearch("", nil)}, Input: []codexapi.Item{
		codexapi.UserMessage("一"), codexapi.ConfigurationUpdate("minimal"), in("orders", modeltest.Call("c0", "refund", "{}")), custom,
		{Type: "web_search_call"}, {Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "想"}}},
		codexapi.ContextOutput("open_file", "a"), codexapi.DeveloperMessage("短")}}
	bare := Request{Input: r.Input[:1]}
	words := Request{Input: []codexapi.Item{{Type: "reasoning", ID: "rs_1", EncryptedContent: "gAAA"},
		{Type: "reasoning", ID: "rs_2", Summary: []codexapi.ContentPart{{Type: "summary_text", Text: "想"}}, EncryptedContent: "想"}}}
	shut := func(id string) string {
		return "The encrypted content for item " + id + " could not be verified. Reason: Encrypted content could not be decrypted or parsed."
	}
	value := func(v string) string {
		return "Invalid value: '" + v + "'. Supported values are: 'additional_tools', 'custom_tool_call', 'message', and 'web_search_call'."
	}
	for _, tt := range []struct {
		code, param, message string
		r                    Request
		want                 Set
	}{
		{"invalid_value", "input[4]", value("web_search_call"), r, WebSearches},
		{"invalid_value", "input[3].type", value("custom_tool_call"), r, CustomTools},
		{"invalid_value", "input[1]", value("configuration_update"), r, Efforts},
		{"invalid_value", "input[4]", value("reasoning"), r, 0},                 // nothing to write in its place
		{"invalid_value", "input[4]", value("tool_search_call"), r, 0},          // there is none
		{"invalid_value", "input[0]", value("web_search_call"), r, WebSearches}, // over a WebSocket, of the last few
		{"invalid_value", "input[4].status", value("done"), r, 0},               // about something else in it
		{"invalid_value", "model", value("web_search_call"), r, 0},              // about something else
		{"rate_limited", "input[4]", value("web_search_call"), r, 0},            // said of something else
		{"unknown_parameter", "input[2].namespace", "x", r, Namespaces},
		{"unknown_parameter", "input[0].namespace", "x", bare, 0},
		{"unsupported_value", "input[1].reasoning.effort", "Unsupported value: 'minimal'", r, Efforts},
		{"array_above_max_length", "input[5].content", "x", r, PlainThoughts},
		{"array_above_max_length", "input[0].content", "x", bare, 0},
		{"invalid_encrypted_content", "", shut("rs_2"), words, PlainThoughts},
		{"invalid_encrypted_content", "", shut("rs_1"), words, 0}, // Lesson 103
		{"invalid_encrypted_content", "", shut("rs_21"), words, 0},
		{"invalid_encrypted_content", "", "x", words, 0}, // it does not say which
		{"string_above_max_length", "input[2].call_id", "x", r, LongCallIDs},
		{"string_above_max_length", "messages[2].tool_calls[0].id", "x", r, LongCallIDs},
		{"string_above_max_length", "messages[3].tool_call_id", "x", r, LongCallIDs},
		{"string_above_max_length", "messages[3].content", "x", r, 0},
		{"missing_required_parameter", "input[6].call_id", "x", r, LoneOutputs},
		{"invalid_value", "input[7].role", value("developer"), r, DeveloperRole},
		{"invalid_value", "tools[0].type", value("namespace"), r, Namespaces},
		{"invalid_value", "tools[2].type", value("custom"), r, CustomTools},
		{"invalid_value", "tools[2]", value("tool_search"), r, ToolSearches},
		{"invalid_value", "tools[2].name", value("custom"), r, 0},
		{"invalid_value", "input[0]", value("additional_tools"), Request{Input: r.Input, Lite: true}, ToolLists},
		{"invalid_value", "input[0]", value("additional_tools"), Request{Input: r.Input}, 0},
		{"", "", `input[4]: unknown input item type: "web_search_call"`, r, WebSearches},
		{"", "", `input[0]: unknown input item type: "additional_tools"`, Request{Input: r.Input, Lite: true}, ToolLists},
		{"", "", `input[0]: unknown input item type: "diary"`, r, 0},
		{"", "", "Failed to deserialize the JSON body into the target type: input: missing field `call_id`", r, LoneOutputs},
		{"InvalidParameter", "", "Invalid 'call_id': call_id is required for function_call_output.", r, LoneOutputs},
		{"InvalidParameter", "", "Invalid 'call_id': call_id is required for function_call_output.", bare, 0},
		{"", "", "bad request", r, 0},
	} {
		what := tt.code + " " + tt.param + " " + tt.message
		if got := Complaint(&codexapi.APIError{StatusCode: 400, Code: tt.code, Param: tt.param, Message: tt.message}, tt.r); got != tt.want {
			t.Errorf("%s: %q, want %q", what, got, tt.want)
		}
		if got := Complaint(fmt.Errorf("turn: %w", &codexapi.StreamError{Event: "error", Code: tt.code, Param: tt.param, Message: tt.message}), tt.r); got != tt.want {
			t.Errorf("in the stream, %s: %q, want %q", what, got, tt.want)
		}
	}
	if got := Complaint(errors.New(`input[4]: unknown input item type: "web_search_call"`), r); got != 0 {
		t.Errorf("no server said so: %q", got)
	}
}

// TestMemory: each kind is heard of once.
func TestMemory(t *testing.T) {
	m := Knowing(Namespaces)
	var heard []string
	m.Learned = func(k Set, n int, err error) { heard = append(heard, fmt.Sprint(n, " ", k, ": ", err)) }
	for _, k := range []Set{Efforts, Namespaces, Efforts} {
		m.Learn(k, 3, errors.New("no"))
	}
	if m.Not() != Namespaces|Efforts || len(heard) != 1 || heard[0] != "3 effort_updates: no" {
		t.Errorf("knows %v, heard %q", m.Not(), heard)
	}
}
