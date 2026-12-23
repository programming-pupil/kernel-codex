package codexapi

import (
	"maps"
	"testing"
)

// Lesson 35: what the server left out of the input, as a reply says it.

// TestDroppedReasoning counts only reasoning items removed, by reason; a
// removal with no reason is "other", and a reply that removed nothing has
// nil.
func TestDroppedReasoning(t *testing.T) {
	r := Response{InputTransformations: []InputTransformation{
		{Type: "reasoning", ID: "rs_1", Action: "removed", Reason: "model_mismatch"},
		{Type: "reasoning", ID: "rs_2", Action: "removed", Reason: "model_mismatch"},
		{Type: "reasoning", ID: "rs_3", Action: "removed", Reason: "turn_boundary"},
		{Type: "reasoning", ID: "rs_4", Action: "removed"},
		{Type: "reasoning", ID: "rs_5", Action: "changed", Reason: "prefix_mismatch"},
		{Type: "message", Action: "removed", Reason: "prefix_mismatch"},
	}}
	want := map[string]int{"model_mismatch": 2, "turn_boundary": 1, "other": 1}
	if got := r.DroppedReasoning(); !maps.Equal(got, want) {
		t.Errorf("DroppedReasoning = %v, want %v", got, want)
	}
	if got := (&Response{}).DroppedReasoning(); got != nil {
		t.Errorf("nothing removed: %v, want nil", got)
	}
}

// TestDroppedReasoningDecoded: the field as the API writes it in the
// completed reply.
func TestDroppedReasoningDecoded(t *testing.T) {
	ev, err := decodeEvent(`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
		`"input_transformations":[{"type":"reasoning","id":"rs_a","action":"removed","reason":"model_mismatch"}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	done, ok := ev.(Completed)
	if !ok {
		t.Fatalf("event %T, want Completed", ev)
	}
	r := Response{InputTransformations: done.InputTransformations}
	if got := r.DroppedReasoning(); !maps.Equal(got, map[string]int{"model_mismatch": 1}) {
		t.Errorf("DroppedReasoning = %v", got)
	}
}
