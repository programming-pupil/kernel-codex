package history

import (
	"encoding/json"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestRecordKeepsOrder records two turns and gets back every item, in the
// order recorded.
func TestRecordKeepsOrder(t *testing.T) {
	var h History
	h.Record(codexapi.DeveloperMessage("回答一句话。"), codexapi.UserMessage("问题 1"))
	h.Record(
		codexapi.Item{Type: "reasoning", ID: "rs_1", EncryptedContent: "gAAA"},
		codexapi.Item{Type: "message", Role: "assistant", Phase: "final_answer",
			Content: []codexapi.ContentPart{{Type: "output_text", Text: "答案 1"}}},
	)
	h.Record(codexapi.UserMessage("问题 2"))

	got := h.ForPrompt()
	want := []string{"developer", "user", "reasoning", "assistant final_answer", "user"}
	if len(got) != len(want) || h.Len() != len(want) {
		t.Fatalf("got %d items (Len %d), want %d", len(got), h.Len(), len(want))
	}
	for i, it := range got {
		var s string
		switch it.Type {
		case "message":
			s = it.Role
			if it.Phase != "" {
				s += " " + it.Phase
			}
		default:
			s = it.Type
		}
		if s != want[i] {
			t.Errorf("item %d = %s, want %s", i, s, want[i])
		}
	}
}

// TestForPromptIsACopy changes everything it can reach in what ForPrompt
// returned, and in what it passed to Record: the history stays the same.
func TestForPromptIsACopy(t *testing.T) {
	var h History
	msg := codexapi.Item{Type: "message", Role: "assistant", Phase: "commentary",
		Content: []codexapi.ContentPart{{Type: "output_text", Text: "我先看 go.mod。", Annotations: json.RawMessage(`[]`)}}}
	h.Record(msg)
	before, _ := json.Marshal(h.ForPrompt())

	msg.Content[0].Text = "changed by the caller"
	items := h.ForPrompt()
	items[0].Phase = "final_answer"
	items[0].Content[0].Text = "changed by a reader"
	items[0].Content[0].Annotations[0] = 'x'
	_ = append(items, codexapi.UserMessage("extra"))

	after, _ := json.Marshal(h.ForPrompt())
	if string(after) != string(before) {
		t.Errorf("history changed\nbefore: %s\n after: %s", before, after)
	}
}
