package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

var noArgs = json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)

// digit is a tool with a bug: it trusts the model to stay within 0 to 2.
func digit() tools.Tool {
	spec := codexapi.FunctionTool("digit", "把 0 到 2 的数字写成汉字。",
		json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}`))
	return tools.New(spec, func(_ context.Context, args struct{ N int }) (string, error) {
		digits := []string{"零", "一", "二"}
		return digits[args.N], nil // the bug: no check that n is in range
	})
}

// named returns a tool that only has a name, for the tests about names
// and order.
func named(name string) tools.Tool {
	return tools.New(codexapi.FunctionTool(name, name, noArgs), func(context.Context, struct{}) (string, error) {
		return name, nil
	})
}

func names(specs []codexapi.Tool) []string {
	var s []string
	for _, spec := range specs {
		s = append(s, spec.Name)
	}
	return s
}

// TestNewRegistryRefusesMistakes: two tools with one name, or a tool
// without a name, is a bug in the program; it shows at startup.
func TestNewRegistryRefusesMistakes(t *testing.T) {
	tests := []struct {
		name  string
		tools []tools.Tool
		want  string
	}{
		{"twice", []tools.Tool{named("a"), add(), named("a")}, "tools: tool a registered twice"},
		{"no name", []tools.Tool{add(), named("")}, "tools: a tool without a name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := tools.NewRegistry(tt.tools...)
			if r != nil || err == nil || err.Error() != tt.want {
				t.Errorf("NewRegistry = %v, %v; want nil, %q", r, err, tt.want)
			}
		})
	}
	defer func() {
		if v := recover(); v == nil {
			t.Error("MustRegistry did not panic on a name registered twice")
		}
	}()
	tools.MustRegistry(add(), add())
}

// TestSpecsKeepOrder: the descriptions come out in the order the tools
// were registered, the same every time. A registry that ranged over its
// map would shuffle them, and every request would start differently.
func TestSpecsKeepOrder(t *testing.T) {
	order := []string{"read_file", "list_dir", "grep", "apply_patch", "exec_command", "update_plan"}
	var ts []tools.Tool
	for _, name := range order {
		ts = append(ts, named(name))
	}
	r := tools.MustRegistry(ts...)
	for i := range 100 {
		if got := names(r.Specs()); !slices.Equal(got, order) {
			t.Fatalf("call %d: Specs = %v, want %v", i+1, got, order)
		}
	}
	specs := r.Specs()
	specs[0].Name = "changed"
	if got := r.Specs()[0].Name; got != "read_file" {
		t.Errorf("changing what Specs returned changed the registry: %q", got)
	}
}

// TestRunAlwaysAnswers: whatever goes wrong, a call gets one result, and
// the result says what went wrong.
func TestRunAlwaysAnswers(t *testing.T) {
	r := tools.MustRegistry(add(), digit())
	tests := []struct {
		name, tool, args, want string
	}{
		{"runs", "add", `{"a":1,"b":2}`, "|||"},
		{"unknown tool", "rm", `{"path":"go.mod"}`, "error: unknown tool rm"},
		{"bad arguments", "add", `{"a":1,`, "error: arguments are not valid JSON: unexpected end of JSON input"},
		{"the tool fails", "add", `{"a":-1,"b":2}`, "error: only numbers from 0 up"},
		{"the tool panics", "digit", `{"n":7}`, "error: digit panicked: runtime error: index out of range [7] with length 3"},
		{"and runs again", "digit", `{"n":2}`, "二"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := r.Run(context.Background(), codexapi.Item{Type: "function_call", CallID: "call_1", Name: tt.tool, Arguments: tt.args})
			if got != tt.want {
				t.Errorf("Run = %q, want %q", got, tt.want)
			}
		})
	}
}

// echo implements Tool by hand, without New, and says what it was given.
type echo struct{}

func (echo) Spec() codexapi.Tool {
	return codexapi.FunctionTool("echo", "原样说出这次调用。", noArgs)
}

func (echo) Handle(_ context.Context, call tools.Call) (string, error) {
	return fmt.Sprintf("%s %s %s", call.ID, call.Name, call.Arguments), nil
}

// TestRunPassesTheCall: the tool gets the call_id, the name and the
// arguments as the model wrote them.
func TestRunPassesTheCall(t *testing.T) {
	r := tools.MustRegistry(echo{})
	got := r.Run(context.Background(), codexapi.Item{Type: "function_call", CallID: "call_9", Name: "echo", Arguments: `{ }`})
	if want := "call_9 echo { }"; got != want {
		t.Errorf("Run = %q, want %q", got, want)
	}
	if !strings.Contains(r.Specs()[0].Description, "原样") {
		t.Errorf("Specs = %+v", r.Specs())
	}
}
