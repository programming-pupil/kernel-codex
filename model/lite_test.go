package model_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// sent is a request as the server got it: the body, and whether it came
// with the Responses Lite header.
type sent struct {
	body map[string]any
	lite bool
}

// recorder answers every request with a 400 and keeps what it got: the
// test is about the request, not the reply.
func recorder(t *testing.T) (*codexapi.Client, *[]sent) {
	t.Helper()
	var got []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("body is not JSON: %v", err)
		}
		got = append(got, sent{body, r.Header.Get(codexapi.ResponsesLiteHeader) == "true"})
		http.Error(w, `{"error":{"message":"recorded","type":"invalid_request_error"}}`, http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	return &codexapi.Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}, &got
}

// TestLiteRequest sends one prompt both ways, through both real Models:
// with ResponsesLite the tools move into the head of the input, and the
// request carries what the server holds Lite to; the prompt the engine
// passed is left as it was.
func TestLiteRequest(t *testing.T) {
	client, got := recorder(t)
	params := json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)
	input := make([]codexapi.Item, 1, 4) // room to grow: an append in place would show
	input[0] = codexapi.UserMessage("go.mod 里写的是哪个 Go 版本？")
	p := model.Prompt{Model: "gpt-6-luna", Input: input, Reasoning: &codexapi.Reasoning{Effort: "low"},
		Tools: []codexapi.Tool{codexapi.FunctionTool("read_file", "读一个文件。", params)}}
	for _, lite := range []bool{true, false} {
		p.ResponsesLite = lite
		for _, m := range []model.Model{model.Streaming{Client: client}, model.Responses{Client: client}} {
			if _, err := m.Stream(context.Background(), p); err == nil {
				t.Fatal("no error from a 400")
			}
		}
	}
	if len(*got) != 4 {
		t.Fatalf("%d requests, want 4", len(*got))
	}
	for i, s := range *got {
		lite := i < 2
		in := s.body["input"].([]any)
		head := in[0].(map[string]any)
		_, tools := s.body["tools"]
		parallel, hasParallel := s.body["parallel_tool_calls"]
		reasoning := s.body["reasoning"].(map[string]any)
		if lite {
			if !s.lite || len(in) != 2 || head["type"] != "additional_tools" || head["role"] != "developer" || tools ||
				parallel != false || reasoning["context"] != "all_turns" || reasoning["effort"] != "low" {
				t.Errorf("Lite request %d: header %v, body %v", i, s.lite, s.body)
			}
			ns := head["tools"].([]any)[0].(map[string]any)
			if ns["name"] != "functions" || ns["tools"].([]any)[0].(map[string]any)["name"] != "read_file" {
				t.Errorf("Lite request %d: additional_tools %v", i, head)
			}
		} else if s.lite || len(in) != 1 || !tools || hasParallel || reasoning["context"] != nil {
			t.Errorf("plain request %d: header %v, body %v", i, s.lite, s.body)
		}
	}
	if p.Reasoning.Context != "" || len(p.Input) != 1 || input[:2][1].Type != "" {
		t.Errorf("the prompt changed: reasoning %+v, input %q", p.Reasoning, input[:2])
	}
}

// TestLiteWithoutTools: a Lite request with no tools has no
// additional_tools item, as in Codex; the rest of Lite stays.
func TestLiteWithoutTools(t *testing.T) {
	client, got := recorder(t)
	p := model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hi")}, ResponsesLite: true}
	_, _ = model.Streaming{Client: client}.Stream(context.Background(), p)
	s := (*got)[0]
	in := s.body["input"].([]any)
	if !s.lite || len(in) != 1 || s.body["parallel_tool_calls"] != false ||
		s.body["reasoning"].(map[string]any)["context"] != "all_turns" {
		t.Errorf("header %v, body %v", s.lite, s.body)
	}
}

// TestLiteHostedTools: in a Lite request, a tool the server runs is not
// hidden among the functions of additional_tools, where the server was
// seen to say nothing of it: it stays in the tools field, and the server
// refuses the request. So a program that asks in Lite's way with web
// search on learns of it. Lesson 63.
func TestLiteHostedTools(t *testing.T) {
	client, got := recorder(t)
	search := codexapi.HostedWebSearch(codexapi.WebSearch{})
	file := codexapi.FunctionTool("read_file", "读一个文件。", json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`))
	for _, tools := range [][]codexapi.Tool{{search, file}, {search}} {
		_, _ = model.Streaming{Client: client}.Stream(context.Background(), model.Prompt{Model: "gpt-6-luna",
			Input: []codexapi.Item{codexapi.UserMessage("hi")}, Tools: tools, ResponsesLite: true})
		body := (*got)[len(*got)-1].body
		if left, _ := body["tools"].([]any); len(left) != 1 || left[0].(map[string]any)["type"] != "web_search" {
			t.Errorf("tools %v, want web_search alone", body["tools"])
		}
		in := body["input"].([]any)
		if len(in) != len(tools) { // the message, and additional_tools if there is a function
			t.Errorf("%d tools: %d items in the input: %v", len(tools), len(in), in)
		}
		if head := in[0].(map[string]any); len(tools) == 2 && len(head["tools"].([]any)) != 1 {
			t.Errorf("additional_tools: %v", head)
		}
	}
}

// TestDeclared: the input tells of the tools. They are not told of again, and
// one the server runs stays in the tools field. Lesson 85.
func TestDeclared(t *testing.T) {
	client, got := recorder(t)
	file := codexapi.FunctionTool("read_file", "读一个文件。", json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`))
	given, err := codexapi.AdditionalTools([]codexapi.Tool{file})
	if err != nil {
		t.Fatal(err)
	}
	tools := []codexapi.Tool{file, codexapi.HostedWebSearch(codexapi.WebSearch{})}
	for _, lite := range []bool{true, false} {
		_, _ = model.Streaming{Client: client}.Stream(t.Context(), model.Prompt{Model: "gpt-6-luna",
			Input: []codexapi.Item{given, codexapi.UserMessage("hi")}, Tools: tools, ResponsesLite: lite, Declared: true})
		body := (*got)[len(*got)-1].body
		if in := body["input"].([]any); len(in) != 2 {
			t.Errorf("Lite %v: the input is %v", lite, in)
		}
		if left, _ := body["tools"].([]any); len(left) != 1 || left[0].(map[string]any)["type"] != "web_search" {
			t.Errorf("Lite %v: tools %v, want web_search alone", lite, body["tools"])
		}
	}
	if tools[0].Name != "read_file" || len(tools) != 2 {
		t.Errorf("the prompt's tools changed: %+v", tools)
	}
}
