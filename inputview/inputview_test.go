package inputview_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/inputview"
)

// TestToolOutputs: an output says which call it answers, or, one that answers
// none, that, and by which name it goes. Lesson 82.
func TestToolOutputs(t *testing.T) {
	calls := map[string]int{}
	for _, tt := range []struct {
		it   codexapi.Item
		want string
	}{
		{codexapi.ContextOutput("open_file", "a.go\n"), "function_call_output agent.open_file, no call: a.go"},
		{codexapi.FunctionCallOutput("call_x", "a.go\n"), "function_call_output <CALL 1>: a.go"},
	} {
		if got := inputview.Item(tt.it, calls); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

// TestSealed: what the server made of a conversation has nothing to show but its length.
// Lesson 102.
func TestSealed(t *testing.T) {
	for _, tt := range []struct {
		it   codexapi.Item
		want string
	}{
		{codexapi.Item{Type: "compaction", EncryptedContent: "gAAA"}, "compaction <ENCRYPTED, 4 characters>"},
		{codexapi.CompactionTrigger(), "compaction_trigger"},
	} {
		if got := inputview.Item(tt.it, nil); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}
