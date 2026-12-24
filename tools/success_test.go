package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestRunCallSays: RunCall says false for each failure Run lists, true
// for a tool that returned, whatever its output says; and its output is
// Run's. Lesson 49.
func TestRunCallSays(t *testing.T) {
	logSpec := codexapi.Tool{Type: "function", Name: "tail_log",
		Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}
	failSpec := codexapi.Tool{Type: "function", Name: "fail", Parameters: logSpec.Parameters}
	panicSpec := codexapi.Tool{Type: "function", Name: "boom", Parameters: logSpec.Parameters}
	r := tools.MustRegistry(
		tools.New(logSpec, func(context.Context, struct{}) (string, error) {
			return "error: disk full at 03:12\n", nil // a line of the log, not a failure
		}),
		tools.New(failSpec, func(context.Context, struct{}) (string, error) {
			return "", errors.New("the log is gone")
		}),
		tools.New(panicSpec, func(context.Context, struct{}) (string, error) { panic("oops") }),
	)
	tests := []struct {
		name, tool, args string
		success          bool
	}{
		{"output starts with error:", "tail_log", `{}`, true},
		{"the tool's error", "fail", `{}`, false},
		{"a panic", "boom", `{}`, false},
		{"unknown tool", "rm", `{}`, false},
		{"does not fit the schema", "tail_log", `{"n":3}`, false},
		{"not JSON", "tail_log", `{"n":`, false},
	}
	for _, tt := range tests {
		call := modeltest.Call("call_1", tt.tool, tt.args)
		out, ok := r.RunCall(context.Background(), call)
		if ok != tt.success {
			t.Errorf("%s: success = %v, want %v (output %q)", tt.name, ok, tt.success, out)
		}
		if run := r.Run(context.Background(), call); run != out {
			t.Errorf("%s: Run says %q, RunCall %q", tt.name, run, out)
		}
	}
}
