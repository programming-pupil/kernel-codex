package apitest_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

var readFile = codexapi.FunctionTool("read_file", "读一个文件。",
	json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`))

// TestLiteTerms: a request with the Responses Lite header that breaks
// Lite's terms gets the API's 400, word for word (TestLiveLite checks the
// words against the API), and uses no reply; with both terms broken the
// error names reasoning.context, as the API's does. A request that keeps
// them is answered.
func TestLiteTerms(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("go 1.25.0"))
	c := &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}
	yes, no := true, false
	lite := func(context string, parallel *bool) codexapi.ResponsesRequest {
		return codexapi.ResponsesRequest{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hi")},
			Reasoning: &codexapi.Reasoning{Effort: "low", Context: context}, ParallelToolCalls: parallel, ResponsesLite: true}
	}
	for _, tc := range []struct {
		name string
		req  codexapi.ResponsesRequest
		want string // param; "" for no error
	}{
		{"both broken", lite("", nil), "reasoning.context"},
		{"context current_turn", lite("current_turn", &no), "reasoning.context"},
		{"parallel left out", lite("all_turns", nil), "parallel_tool_calls"},
		{"parallel true", lite("all_turns", &yes), "parallel_tool_calls"},
		{"kept", lite("all_turns", &no), ""},
	} {
		st, err := c.Stream(context.Background(), tc.req)
		var ae *codexapi.APIError
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want == "":
			_ = st.Close()
		case !errors.As(err, &ae) || ae.StatusCode != 400 || ae.Code != "unsupported_value" || ae.Param != tc.want:
			t.Errorf("%s: %v (param %q), want a 400 about %s", tc.name, err, paramOf(ae), tc.want)
		case tc.want == "parallel_tool_calls" &&
			ae.Message != "X-OpenAI-Internal-Codex-Responses-Lite requires `parallel_tool_calls` to be false.":
			t.Errorf("%s: message %q", tc.name, ae.Message)
		case tc.want == "reasoning.context" &&
			ae.Message != "X-OpenAI-Internal-Codex-Responses-Lite requires `reasoning.context` to be `all_turns`.":
			t.Errorf("%s: message %q", tc.name, ae.Message)
		}
	}
}

func paramOf(ae *codexapi.APIError) string {
	if ae == nil {
		return ""
	}
	return ae.Param
}

// TestLitePrompt: the server reads a Lite request back into the prompt
// that made it: the tools out of the additional_tools item, the item out
// of the input; Reasoning as sent, Lite's context with it. A plain
// request of the same prompt reads back the same, but for that.
func TestLitePrompt(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	m := client(s)
	p := model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("go.mod 里写的是哪个 Go 版本？")},
		Tools: []codexapi.Tool{readFile}, Reasoning: &codexapi.Reasoning{Effort: "low"}}
	for _, lite := range []bool{true, false} {
		p.ResponsesLite = lite
		st, err := m.Stream(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := model.Collect(st); err != nil {
			t.Fatal(err)
		}
	}
	got := s.Prompts()
	for i, g := range got {
		lite := i == 0
		context := ""
		if lite {
			context = "all_turns"
		}
		if g.ResponsesLite != lite || len(g.Input) != 1 || g.Input[0].Type != "message" ||
			len(g.Tools) != 1 || g.Tools[0].Name != "read_file" || g.Reasoning.Effort != "low" || g.Reasoning.Context != context {
			t.Errorf("prompt %d: %+v", i, g)
		}
	}
}

// TestDeclaredPrompt: the tools are in the history, after the instructions. The
// server reads them back all the same, and none out of a list of none. Of two
// items it moves neither. Lesson 85.
func TestDeclaredPrompt(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	give := func(ts ...codexapi.Tool) codexapi.Item {
		it, err := codexapi.AdditionalTools(ts)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	rules, asks := codexapi.DeveloperMessage("你是店员。"), codexapi.UserMessage("在吗")
	for _, in := range [][]codexapi.Item{{rules, give(readFile), asks}, {rules, give(), asks}, {rules, give(), asks, give(readFile)}} {
		st, err := client(s).Stream(t.Context(), model.Prompt{Model: "gpt-6-luna", Input: in, ResponsesLite: true, Declared: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := model.Collect(st); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range [][2]int{{2, 1}, {2, 0}, {4, 0}} {
		if p := s.Prompts()[i]; len(p.Input) != want[0] || len(p.Tools) != want[1] {
			t.Errorf("prompt %d: %d items, %d tools, want %v", i, len(p.Input), len(p.Tools), want)
		}
	}
}

// TestLiteHostedTool: a tool the server runs, in the tools of a Responses
// Lite request, is refused, in the words the API was seen to use; a
// function there is not, and without the header neither is.
func TestLiteHostedTool(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"), modeltest.Answer("ok"))
	c := &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}
	search, no := codexapi.HostedWebSearch(codexapi.WebSearch{}), false
	for _, tc := range []struct {
		name  string
		lite  bool
		tools []codexapi.Tool
		want  string
	}{
		{"with a function", true, []codexapi.Tool{readFile, search}, "X-OpenAI-Internal-Codex-Responses-Lite only supports " +
			"function tools, custom tools, and client-executed tool search."},
		{"a function alone", true, []codexapi.Tool{readFile}, ""},
		{"not Lite", false, []codexapi.Tool{readFile, search}, ""},
	} {
		st, err := c.Stream(context.Background(), codexapi.ResponsesRequest{Model: "gpt-6-luna", Tools: tc.tools,
			Input: []codexapi.Item{codexapi.UserMessage("hi")}, Reasoning: &codexapi.Reasoning{Context: "all_turns"},
			ParallelToolCalls: &no, ResponsesLite: tc.lite})
		var ae *codexapi.APIError
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want == "":
			_ = st.Close()
		case !errors.As(err, &ae) || ae.StatusCode != 400 || ae.Param != "tools" || ae.Message != tc.want:
			t.Errorf("%s: %v (param %q), want a 400: %s", tc.name, err, paramOf(ae), tc.want)
		}
	}
	last := s.Prompts()[2]
	if got := last.Tools; len(got) != 2 || !got[1].Hosted() || got[1].Name != codexapi.WebSearchTool {
		t.Errorf("the tools in Prompts: %+v", got)
	}
}
