package codexapi

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// TestEvents cuts a real reply, recorded from the OpenAI API, into events:
// it thought, then asked for three files.
func TestEvents(t *testing.T) {
	data, err := os.ReadFile("testdata/response_function_call.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	events := r.Events()
	want := []string{"created", "done reasoning", "done function_call", "done function_call",
		"done function_call", "completed"}
	if len(events) != len(want) {
		t.Fatalf("got %d events, want %d", len(events), len(want))
	}
	for i, ev := range events {
		if got := kind(ev); got != want[i] {
			t.Errorf("event %d is %q, want %q", i, got, want[i])
		}
	}
	// The items go out as they are, in the order of the reply.
	for i, it := range r.Output {
		if done := events[1+i].(OutputItemDone); done.Item.ID != it.ID {
			t.Errorf("event %d carries item %s, want %s", 1+i, done.Item.ID, it.ID)
		}
	}
	first, last := events[0].(Created), events[len(events)-1].(Completed)
	if first.ResponseID != r.ID || last.ResponseID != r.ID {
		t.Errorf("response ids %q, %q, want %q", first.ResponseID, last.ResponseID, r.ID)
	}
	if last.Usage == nil || last.Usage.InputTokens != 119 {
		t.Errorf("completed usage = %+v, want input 119", last.Usage)
	}
	if last.Reasoning == nil || last.Reasoning.Context != "all_turns" {
		t.Errorf("completed reasoning = %+v, want context all_turns", last.Reasoning)
	}
}

// An empty reply is still a whole reply: it starts and it ends.
func TestEventsEmptyReply(t *testing.T) {
	events := (&Response{ID: "resp_1"}).Events()
	if len(events) != 2 || kind(events[0]) != "created" || kind(events[1]) != "completed" {
		t.Errorf("events = %v, want created, completed", events)
	}
}

func kind(ev Event) string {
	switch ev := ev.(type) {
	case Created:
		return "created"
	case OutputItemDone:
		return "done " + ev.Item.Type
	case Completed:
		return "completed"
	}
	return fmt.Sprintf("%T", ev)
}
