package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestGetContextRemaining: a model reads a sentence, a script a number; and neither is told a
// number that nobody knows. Lesson 106.
func TestGetContextRemaining(t *testing.T) {
	reg := MustRegistry(GetContextRemaining())
	for name, tt := range map[string]struct {
		turn       Turn
		text, data string
	}{
		"some":           {Turn{Remaining: func() (int64, bool) { return 9_214, true }}, "You have 9214 tokens left in this context window.", `{"tokens_left":9214}`},
		"none":           {Turn{Remaining: func() (int64, bool) { return 0, true }}, "You have 0 tokens left in this context window.", `{"tokens_left":0}`},
		"nobody knows":   {Turn{Remaining: func() (int64, bool) { return 0, false }}, "You have unknown tokens left in this context window.", `{"tokens_left":null}`},
		"without a turn": {Turn{}, "You have unknown tokens left in this context window.", `{"tokens_left":null}`},
	} {
		out, ok := reg.RunOutput(WithTurn(context.Background(), tt.turn), codexapi.Item{Type: "function_call", CallID: "c", Name: "get_context_remaining", Arguments: "{}"})
		data, err := json.Marshal(out.Data)
		if !ok || err != nil || out.Text != tt.text || string(data) != tt.data {
			t.Errorf("%s: %q, %s, %v, %v", name, out.Text, data, ok, err)
		}
		if err := CheckOutput(GetContextRemaining(), string(data)); err != nil {
			t.Errorf("%s: a script is promised something else: %v", name, err)
		}
	}
}
