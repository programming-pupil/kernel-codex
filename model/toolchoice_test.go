package model_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestToolChoiceSent: the prompt's ToolChoice goes out as tool_choice,
// through both Responses models; nil leaves it out. Chat refuses it
// before anything is sent, as it does what it cannot write. Lesson 49.
func TestToolChoiceSent(t *testing.T) {
	client, got := recorder(t)
	params := json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)
	p := model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("查一下工单 TICKET-42")},
		Tools: []codexapi.Tool{codexapi.FunctionTool("get_ticket", "查工单。", params)}}
	choices := []*codexapi.ToolChoice{nil, {Mode: codexapi.ToolChoiceNone}, {Function: "get_ticket"}}
	for _, c := range choices {
		p.ToolChoice = c
		for _, m := range []model.Model{model.Streaming{Client: client}, model.Responses{Client: client}} {
			if _, err := m.Stream(context.Background(), p); err == nil {
				t.Fatal("no error from a 400")
			}
		}
	}
	want := []string{"<none>", `"none"`, `{"name":"get_ticket","type":"function"}`}
	if len(*got) != 2*len(want) {
		t.Fatalf("%d requests, want %d", len(*got), 2*len(want))
	}
	for i, s := range *got {
		v, ok := s.body["tool_choice"]
		text := "<none>"
		if ok {
			b, _ := json.Marshal(v) // map keys sorted
			text = string(b)
		}
		if text != want[i/2] {
			t.Errorf("request %d: tool_choice %s, want %s", i+1, text, want[i/2])
		}
	}

	c, chatGot := recorder(t)
	p.ToolChoice = &codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}
	_, err := model.Chat{Client: c}.Stream(context.Background(), p)
	var un *model.Unsupported
	if !errors.As(err, &un) || un.What != "which tools the model may call (tool_choice)" {
		t.Errorf("Chat: error %v, want Unsupported tool_choice", err)
	}
	if len(*chatGot) != 0 {
		t.Errorf("Chat: %d requests went out", len(*chatGot))
	}
}

// TestToolChoiceDroppedGoesWhole: over the WebSocket, the request after
// the engine dropped a tool_choice that made the model call is another
// request, not one that carries on: it goes whole, on the same connection.
// Codex counts the same change (tool_choice_changed, core/src/client.rs).
func TestToolChoiceDroppedGoesWhole(t *testing.T) {
	call := modeltest.Call("call_1", "read_file", `{"path":"a"}`)
	s := apitest.New(t, modeltest.Calls(call), modeltest.Answer("42"))
	m := wsModel(t, s)
	in := []codexapi.Item{codexapi.UserMessage("read a")}
	params := json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)
	p := model.Prompt{Model: "m", Input: in, Tools: []codexapi.Tool{codexapi.FunctionTool("read_file", "读文件。", params)},
		ToolChoice: &codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}}
	out := send(t, m, p)
	p.Input = append(append(in, out...), codexapi.FunctionCallOutput("call_1", "42"))
	p.ToolChoice = nil
	send(t, m, p)
	if got, want := wire(s), []onWire{{1, false, 1}, {1, false, 3}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
}
