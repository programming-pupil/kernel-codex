package modeltest_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestPairingCustom: the API's words for custom calls and results that do
// not pair up, seen from the real one in lesson 56. A function's result
// for a custom call it takes: the call_id is what counts.
func TestPairingCustom(t *testing.T) {
	call := modeltest.CustomCall("call_1", "apply_patch", "*** Begin Patch\n*** End Patch")
	for _, tt := range []struct {
		name  string
		input []codexapi.Item
		want  string
	}{
		{"paired", []codexapi.Item{call, codexapi.ToolOutput(call, "ok")}, ""},
		{"a function's result", []codexapi.Item{call, codexapi.FunctionCallOutput("call_1", "ok")}, ""},
		{"no result", []codexapi.Item{call}, "No tool output found for custom tool call call_1."},
		{"no call", []codexapi.Item{codexapi.ToolOutput(call, "ok")}, "No tool call found for custom tool call output with call_id call_1."},
	} {
		err := modeltest.PairingError(tt.input)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
}
