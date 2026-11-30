package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// add is the tool of these tests: it adds two numbers.
type addArgs struct {
	A int `json:"a"`
	B int `json:"b"`
}

var addSpec = codexapi.FunctionTool("add", "把两个整数加起来。",
	json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"},"b":{"type":"integer"}},`+
		`"required":["a","b"],"additionalProperties":false}`))

func add() tools.Tool {
	return tools.New(addSpec, func(_ context.Context, args addArgs) (string, error) {
		if args.A < 0 || args.B < 0 {
			return "", errors.New("only numbers from 0 up")
		}
		return strings.Repeat("|", args.A+args.B), nil
	})
}

// TestNewKeepsBothHalves: the description and the code come out of one
// value.
func TestNewKeepsBothHalves(t *testing.T) {
	tool := add()
	if got := tool.Spec().Name; got != "add" {
		t.Errorf("Spec().Name = %q, want add", got)
	}
	out, err := tool.Handle(context.Background(), tools.Call{ID: "call_1", Name: "add", Arguments: `{"a":2,"b":3}`})
	if err != nil || out != "|||||" {
		t.Errorf("Handle = %q, %v; want |||||, nil", out, err)
	}
}

// TestNewDecodesArguments: arguments that do not decode never reach the
// function; the error says why, for the model to fix its call.
func TestNewDecodesArguments(t *testing.T) {
	tests := []struct {
		name, args, want string
	}{
		{"cut short", `{"a":2,`, "arguments are not valid JSON: unexpected end of JSON input"},
		{"not an object", `[2,3]`, "arguments are not valid JSON: json: cannot unmarshal array"},
		{"wrong type", `{"a":"2","b":3}`, "arguments are not valid JSON: json: cannot unmarshal string"},
		{"the tool says no", `{"a":-1,"b":3}`, "only numbers from 0 up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := add().Handle(context.Background(), tools.Call{Name: "add", Arguments: tt.args})
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("Handle(%s) error = %v, want it to start with %q", tt.args, err, tt.want)
			}
		})
	}
}
