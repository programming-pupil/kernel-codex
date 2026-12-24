package model_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// TestParallelToolCallsSent: the prompt's ParallelToolCalls goes out as
// it says; nil leaves it out. Responses Lite sends false whatever it
// says, as Codex does. Chat refuses it. Lesson 49.
func TestParallelToolCallsSent(t *testing.T) {
	client, got := recorder(t)
	yes, no := true, false
	p := model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("北京、上海、广州天气怎么样？")}}
	for _, tc := range []struct {
		v    *bool
		lite bool
		want string
	}{
		{nil, false, "<none>"},
		{&no, false, "false"},
		{&yes, false, "true"},
		{&yes, true, "false"},
	} {
		p.ParallelToolCalls, p.ResponsesLite = tc.v, tc.lite
		if _, err := (model.Streaming{Client: client}).Stream(context.Background(), p); err == nil {
			t.Fatal("no error from a 400")
		}
		s := (*got)[len(*got)-1]
		v, ok := s.body["parallel_tool_calls"]
		text := "<none>"
		if ok {
			text = fmt.Sprint(v)
		}
		if text != tc.want {
			t.Errorf("%v lite %v: parallel_tool_calls %s, want %s", tc.v, tc.lite, text, tc.want)
		}
	}

	c, chatGot := recorder(t)
	p.ParallelToolCalls, p.ResponsesLite = &no, false
	_, err := model.Chat{Client: c}.Stream(context.Background(), p)
	var un *model.Unsupported
	if !errors.As(err, &un) || un.What != "whether one reply may hold several calls (parallel_tool_calls)" {
		t.Errorf("Chat: error %v, want Unsupported parallel_tool_calls", err)
	}
	if len(*chatGot) != 0 {
		t.Errorf("Chat: %d requests went out", len(*chatGot))
	}
}
