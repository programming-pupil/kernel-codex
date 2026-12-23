package modeltest

import (
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// Lesson 35: the fake server's rule for reasoning another model wrote.

// TestReadable: the same family, the same tier or a more capable one.
func TestReadable(t *testing.T) {
	tests := []struct {
		from, to string
		want     bool
	}{
		{"gpt-6-luna", "gpt-6-luna", true},
		{"gpt-6-luna", "gpt-6-sol", true},        // more capable, same family
		{"gpt-6-sol", "gpt-6-luna", false},       // less capable
		{"gpt-6-luna", "gpt-5.6-luna", false},    // another family
		{"gpt-5.6-terra", "gpt-5.6-astra", true}, // more capable
		{"gpt-5.5", "gpt-5.5", true},
		{"gpt-5.5", "gpt-6-luna", false}, // no tier: only its own
		{"m", "n", false},
	}
	for _, tt := range tests {
		if got := Readable(tt.from, tt.to); got != tt.want {
			t.Errorf("Readable(%q, %q) = %v, want %v", tt.from, tt.to, got, tt.want)
		}
	}
}

// TestDropped: only the reasoning the prompt's model may not read, in the
// order of the input; a reasoning item not written by Reasoning stays.
func TestDropped(t *testing.T) {
	luna, sol, other := Reasoning("gpt-6-luna"), Reasoning("gpt-6-sol"), codexapi.Item{Type: "reasoning", ID: "rs_x", EncryptedContent: "gAAAA"}
	if !strings.HasPrefix(luna.EncryptedContent, "fake:gpt-6-luna:") {
		t.Fatalf("Reasoning wrote %q", luna.EncryptedContent)
	}
	in := []codexapi.Item{codexapi.UserMessage("一"), luna, Message("final_answer", "一。"), sol, other}
	got := Dropped(model.Prompt{Model: "gpt-6-luna", Input: in})
	want := []codexapi.InputTransformation{{Type: "reasoning", ID: sol.ID, Action: "removed", Reason: "model_mismatch"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("on gpt-6-luna: %+v, want %+v", got, want)
	}
	if got := Dropped(model.Prompt{Model: "gpt-6-sol", Input: in}); got != nil {
		t.Errorf("on gpt-6-sol: %+v, want none", got)
	}
	if got := Dropped(model.Prompt{Model: "gpt-5.6-luna", Input: in}); len(got) != 2 || got[0].ID != luna.ID || got[1].ID != sol.ID {
		t.Errorf("on gpt-5.6-luna: %+v, want both", got)
	}
}

// TestCompleting changes the Completed only, and leaves the reply it
// came from as it was.
func TestCompleting(t *testing.T) {
	r := Answer("好。")
	r2 := r.Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{TotalTokens: 300_000} })
	if done := r2.Events[len(r2.Events)-1].(codexapi.Completed); done.Usage == nil || done.Usage.TotalTokens != 300_000 {
		t.Errorf("Completed %+v", done)
	}
	if done := r.Events[len(r.Events)-1].(codexapi.Completed); done.Usage != nil {
		t.Errorf("the reply it came from changed: %+v", done)
	}
}
