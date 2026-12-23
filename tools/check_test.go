package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// weatherArgs and weatherSchema are a tool written without strict mode in
// mind: unit may be left out.
type weatherArgs struct {
	City string `json:"city"`
	Unit string `json:"unit"`
}

const weatherSchema = `{"type":"object","properties":{"city":{"type":"string"},` +
	`"unit":{"type":"string","enum":["c","f"]}},"required":["city"],"additionalProperties":false}`

// weather returns a get_weather tool with the given strictness, and the
// arguments it was run with, if it ran.
func weather(strict bool) (tools.Tool, *[]weatherArgs) {
	spec := codexapi.FunctionTool("get_weather", "查一个城市现在的天气。", json.RawMessage(weatherSchema))
	spec.Strict = strict
	var ran []weatherArgs
	return tools.New(spec, func(_ context.Context, a weatherArgs) (string, error) {
		ran = append(ran, a)
		return a.City + " 晴 " + a.Unit, nil
	}), &ran
}

// TestCheckRefuses: what the server would answer with a 400, for the whole
// request, shows at startup instead.
func TestCheckRefuses(t *testing.T) {
	lax, _ := weather(true) // strict, but unit is not required
	long := strings.Repeat("w", 129)
	for _, tc := range []struct {
		name string
		spec codexapi.Tool
		want string
	}{
		{"strict without required", lax.Spec(),
			`tools: get_weather: not a schema strict mode takes: At schema path /, required must include declared property "unit"`},
		{"a dot", codexapi.FunctionTool("weather.get", "", noArgs),
			`tools: tool name "weather.get": only letters, digits, _ and - (the server's ^[a-zA-Z0-9_-]+$)`},
		{"Chinese", codexapi.FunctionTool("查天气", "", noArgs),
			`tools: tool name "查天气": only letters, digits, _ and - (the server's ^[a-zA-Z0-9_-]+$)`},
		{"129 letters", codexapi.FunctionTool(long, "", noArgs),
			"tools: tool name wwwwwwwwwwwwwwwwwwww…: 129 characters, at most 128"},
		{"not JSON", codexapi.Tool{Type: "function", Name: "x", Parameters: json.RawMessage(`{"type":`)},
			"tools: x: parameters are not JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tools.Check(tc.spec)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("Check = %v\nwant    %s", err, tc.want)
			}
			if r, err := tools.NewRegistry(tools.New(tc.spec, func(context.Context, struct{}) (string, error) { return "", nil })); r != nil || err == nil {
				t.Errorf("NewRegistry = %v, %v; want the same error", r, err)
			}
		})
	}
	// 128 letters, and every character the server takes, are fine.
	for _, name := range []string{strings.Repeat("w", 128), "get_Weather-2"} {
		if err := tools.Check(codexapi.FunctionTool(name, "", noArgs)); err != nil {
			t.Errorf("Check(%q) = %v", name, err)
		}
	}
}

// TestRunChecksArguments: without strict, the model may leave out what is
// required, misspell a property, send the wrong type. Before lesson 47 the
// tool ran anyway, with a zero value; now the model hears where its
// arguments went wrong, all of it at once, and the tool does not run.
func TestRunChecksArguments(t *testing.T) {
	tool, ran := weather(false)
	r := tools.MustRegistry(tool)
	for _, tc := range []struct{ args, want string }{
		{`{"city":"北京"}`, "北京 晴 "},
		{`{"city":"北京","unit":"f"}`, "北京 晴 f"},
		{`{"location":"北京","unit":"k"}`, "error: the arguments do not fit the schema of get_weather:\n" +
			"/: missing required property \"city\"\n" +
			`/location: unexpected property (the schema has no "location")` + "\n" +
			`/unit: "k" is not one of "c", "f"`},
		{`{"city":["北京"]}`, "error: the arguments do not fit the schema of get_weather:\n/city: want string, got array"},
	} {
		call := codexapi.Item{Type: "function_call", CallID: "call_1", Name: "get_weather", Arguments: tc.args}
		if got := r.Run(context.Background(), call); got != tc.want {
			t.Errorf("Run(%s) = %q\nwant %q", tc.args, got, tc.want)
		}
	}
	if len(*ran) != 2 {
		t.Errorf("the tool ran %d times, want 2 (only for the arguments that fit)", len(*ran))
	}
}
