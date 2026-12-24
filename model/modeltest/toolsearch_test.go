package modeltest_test

import (
	"errors"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestPairingToolSearch: a tool_search_call needs its answer, and an answer
// its call; a search the server ran by itself needs neither. Lesson 65.
func TestPairingToolSearch(t *testing.T) {
	call := modeltest.ToolSearchCall("call_1", `{"query":"refund"}`)
	out := codexapi.ToolOutput(call, "")
	server := codexapi.Item{Type: "tool_search_call", Execution: "server", Arguments: "{}"}
	for _, tc := range []struct {
		name  string
		input []codexapi.Item
		want  string
	}{
		{"both", []codexapi.Item{call, out}, ""},
		{"the server's", []codexapi.Item{server}, ""},
		{"no result", []codexapi.Item{call}, "No tool output found for tool search call call_1."},
		{"no call", []codexapi.Item{out}, "No tool call found for tool search output with call_id call_1."},
	} {
		got := ""
		var e *codexapi.APIError
		if errors.As(modeltest.PairingError(tc.input), &e) {
			got = e.Message
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
