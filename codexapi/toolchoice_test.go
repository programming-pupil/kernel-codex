package codexapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestToolChoiceJSON: each kind is written the way the API takes it, and
// reads back the same. Lesson 49.
func TestToolChoiceJSON(t *testing.T) {
	for _, tc := range []struct {
		c    codexapi.ToolChoice
		want string
	}{
		{codexapi.ToolChoice{}, `"auto"`},
		{codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone}, `"none"`},
		{codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}, `"required"`},
		{codexapi.ToolChoice{Function: "get_ticket"}, `{"type":"function","name":"get_ticket"}`},
		{codexapi.ToolChoice{Allowed: []string{"get_ticket", "get_weather"}},
			`{"type":"allowed_tools","mode":"auto","tools":[{"type":"function","name":"get_ticket"},{"type":"function","name":"get_weather"}]}`},
		{codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired, Allowed: []string{"get_ticket"}},
			`{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"get_ticket"}]}`},
	} {
		b, err := json.Marshal(tc.c)
		if err != nil || string(b) != tc.want {
			t.Errorf("%+v: %s %v,\nwant %s", tc.c, b, err, tc.want)
			continue
		}
		var back codexapi.ToolChoice
		if err := json.Unmarshal(b, &back); err != nil {
			t.Errorf("%s: read back: %v", b, err)
			continue
		}
		if again, _ := json.Marshal(back); string(again) != tc.want {
			t.Errorf("%s read back as %+v, written %s", b, back, again)
		}
	}
	var c codexapi.ToolChoice
	if err := json.Unmarshal([]byte(`{"type":"mcp","server_label":"deepwiki"}`), &c); err == nil {
		t.Errorf("a kind kcodex does not send read as %+v, want an error", c)
	}
}

// TestRequestToolChoiceOrder: tool_choice goes right after tools, as in
// Codex's ResponsesApiRequest; nil leaves it out.
func TestRequestToolChoiceOrder(t *testing.T) {
	tool := codexapi.FunctionTool("get_ticket", "查工单。", json.RawMessage(`{"type":"object","properties":{}}`))
	req := codexapi.ResponsesRequest{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("你好")},
		Tools: []codexapi.Tool{tool}}
	b, _ := json.Marshal(req)
	if strings.Contains(string(b), "tool_choice") {
		t.Errorf("nil ToolChoice sent: %s", b)
	}
	no := false
	req.ToolChoice = &codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone}
	req.ParallelToolCalls = &no
	b, _ = json.Marshal(req)
	s := string(b)
	tools, choice, parallel := strings.Index(s, `"tools":`), strings.Index(s, `"tool_choice":"none"`), strings.Index(s, `"parallel_tool_calls":false`)
	if tools < 0 || choice < tools || parallel < choice {
		t.Errorf("want tools, tool_choice, parallel_tool_calls in that order: %s", s)
	}
}

// TestToolChoiceForces: what makes the model call, and what does not.
func TestToolChoiceForces(t *testing.T) {
	for _, tc := range []struct {
		c    *codexapi.ToolChoice
		want bool
	}{
		{nil, false},
		{&codexapi.ToolChoice{}, false},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceAuto}, false},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone}, false},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}, true},
		{&codexapi.ToolChoice{Function: "get_ticket"}, true},
		{&codexapi.ToolChoice{Allowed: []string{"get_ticket"}}, false},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired, Allowed: []string{"get_ticket"}}, true},
	} {
		if got := tc.c.Forces(); got != tc.want {
			t.Errorf("%+v Forces() = %v, want %v", tc.c, got, tc.want)
		}
	}
}

// TestToolChoiceCheck: what the server refuses is refused before it is
// sent, in the server's words where it was seen to refuse.
func TestToolChoiceCheck(t *testing.T) {
	fn := func(name string) codexapi.Tool {
		return codexapi.FunctionTool(name, "", json.RawMessage(`{"type":"object","properties":{}}`))
	}
	tools := []codexapi.Tool{fn("get_ticket"), fn("get_weather"), codexapi.NamespaceTool("tickets", "工单", fn("get"))}
	for _, tc := range []struct {
		c     *codexapi.ToolChoice
		tools []codexapi.Tool
		want  string // "" for none
	}{
		{nil, nil, ""},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone}, tools, ""},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}, tools, ""},
		{&codexapi.ToolChoice{Function: "get_ticket"}, tools, ""},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired, Allowed: []string{"get_weather"}}, tools, ""},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}, nil,
			"Tool choice 'required' must be specified with 'tools' parameter."},
		{&codexapi.ToolChoice{Function: "get_stock"}, tools, "Tool choice 'get_stock' not found in 'tools' parameter."},
		// A function in a namespace: not found by its own name.
		{&codexapi.ToolChoice{Function: "get"}, tools, "Tool choice 'get' not found in 'tools' parameter."},
		{&codexapi.ToolChoice{Mode: "any"}, tools, `unknown tool_choice mode "any"`},
		{&codexapi.ToolChoice{Function: "get_ticket", Allowed: []string{"get_ticket"}}, tools, "give one of the two"},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone, Function: "get_ticket"}, tools, "leave the mode out"},
		{&codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone, Allowed: []string{"get_ticket"}}, tools, `mode "none"`},
		{&codexapi.ToolChoice{Allowed: []string{}}, tools, "names no tool"},
		{&codexapi.ToolChoice{Allowed: []string{"get_ticket", "get", "get_stock"}}, tools, "functions sent: get, get_stock"},
	} {
		err := tc.c.Check(tc.tools)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%+v: %v, want none", tc.c, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%+v: %v, want %q", tc.c, err, tc.want)
		}
	}
}
