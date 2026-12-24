package kcodex_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAgentToolChoice, at both layers: Config.ToolChoice goes with each
// turn's first request; once the model has called, the request after it
// leaves it out. Lesson 49.
func TestAgentToolChoice(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			choice := &kcodex.ToolChoice{Function: "read_file"}
			cfg := kcodex.Config{ToolChoice: choice}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg, Files: map[string]string{"a.txt": "42\n"}},
				modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"a.txt"}`)),
				modeltest.Answer("a.txt 里是 42。"),
				modeltest.Calls(modeltest.Call("c2", "read_file", `{"path":"a.txt"}`)),
				modeltest.Answer("还是 42。"))
			for _, q := range []string{"a.txt 里是什么？", "再看一次。"} {
				if _, err := h.Run(q); err != nil {
					t.Fatal(err)
				}
			}
			choice.Function = "list_dir" // the Agent took a copy
			var sent []string
			for _, p := range h.Prompts() {
				b, _ := json.Marshal(p.ToolChoice)
				sent = append(sent, string(b))
			}
			fn := `{"type":"function","name":"read_file"}`
			if want := []string{fn, "null", fn, "null"}; !slices.Equal(sent, want) {
				t.Errorf("sent %q,\nwant %q", sent, want)
			}
		})
	}
}

// TestNewChecksToolChoice: one the server would refuse with the Agent's
// tools is refused when the Agent is made, in the server's words.
func TestNewChecksToolChoice(t *testing.T) {
	_, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna",
		ToolChoice: &kcodex.ToolChoice{Mode: kcodex.ToolChoiceRequired}})
	want := "kcodex: Config.ToolChoice: Tool choice 'required' must be specified with 'tools' parameter."
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("New: %v, want %q", err, want)
	}
}
