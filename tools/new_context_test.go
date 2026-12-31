package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestNewContext: it says that a new window starts if there will be one, and with a note. Lesson 107.
func TestNewContext(t *testing.T) {
	reg := MustRegistry(NewContext())
	yes := func() error { return nil }
	for name, tt := range map[string]struct {
		window func() error
		args   string
		want   string // how the output starts
		note   string
	}{
		"with a note":     {yes, `{"note":" 先做 b \n"}`, NewContextStarts, "先做 b"},
		"without":         {yes, `{}`, "error: the arguments do not fit the schema of new_context:", ""},
		"an empty one":    {yes, `{"note":" \n"}`, "error: the note is empty.", ""},
		"no JSON":         {yes, `{"note":`, "error: ", ""},
		"not now":         {func() error { return errors.New("not now") }, `{"note":"b"}`, "error: not now", ""},
		"without windows": {nil, `{"note":"b"}`, "error: there are no new context windows here.", ""},
	} {
		call := codexapi.Item{Type: "function_call", CallID: "c", Name: "new_context", Arguments: tt.args}
		out, ok := reg.RunOutput(WithTurn(context.Background(), Turn{NewWindow: tt.window}), call)
		if !strings.HasPrefix(out.Text, tt.want) || ok != (tt.note != "") {
			t.Errorf("%s: %v, %q", name, ok, out.Text)
		}
		if note, asks := AsksForNewContext(call, codexapi.ToolResult(call, out)); note != tt.note || asks != ok {
			t.Errorf("%s: it asks for one: %v, with %q", name, asks, note)
		}
	}
}

// TestAsksForNewContext: nobody else's call does, nor another's output.
func TestAsksForNewContext(t *testing.T) {
	call := codexapi.Item{Type: "function_call", CallID: "c", Name: "new_context", Arguments: `{"note":"b"}`}
	other, custom, spaced := call, call, call
	other.Name, custom.Type, spaced.Namespace = "exec_command", "custom_tool_call", "shop"
	for name, tt := range map[string]struct {
		call, output codexapi.Item
		want         bool
	}{
		"it":                  {call, codexapi.ToolOutput(call, NewContextStarts), true},
		"another tool's":      {other, codexapi.ToolOutput(other, NewContextStarts), false},
		"a program's":         {spaced, codexapi.ToolOutput(spaced, NewContextStarts), false},
		"text":                {custom, codexapi.ToolOutput(custom, NewContextStarts), false},
		"another call's":      {call, codexapi.FunctionCallOutput("d", NewContextStarts), false},
		"stopped":             {call, codexapi.ToolOutput(call, "aborted by user after 0.1s"), false},
		"with something more": {call, codexapi.ToolOutput(call, NewContextStarts+" No."), false},
	} {
		if _, got := AsksForNewContext(tt.call, tt.output); got != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// TestWithNewContextWords: the catalog's words are used; its parameters are not, for they would
// have no note.
func TestWithNewContextWords(t *testing.T) {
	own, words, params := NewContext().Spec(), "换一个。", `{"type":"object","properties":{}}`
	for name, tt := range map[string]struct {
		m    *models.ToolMessage
		want string
		says string
	}{
		"none":           {nil, own.Description, ""},
		"words":          {&models.ToolMessage{Description: &words}, words, ""},
		"and parameters": {&models.ToolMessage{Description: &words, Parameters: &params}, words, "kcodex's own are used"},
	} {
		got, err := WithNewContextWords(own, tt.m)
		if got.Description != tt.want || string(got.Parameters) != string(own.Parameters) {
			t.Errorf("%s: %q, %s", name, got.Description, got.Parameters)
		}
		if (err == nil) != (tt.says == "") || err != nil && !strings.Contains(err.Error(), tt.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestNewContextNotInScripts: a script that calls it has none; the model has it beside exec.
func TestNewContextNotInScripts(t *testing.T) {
	if !NewContext().Spec().DirectOnly {
		t.Error("a script may call it")
	}
}
