package session

import (
	"encoding/json"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestRestoreToolSearch: a file that ends after a search was asked for, the
// process killed before it was answered: the call is answered with no
// tools, and the API takes the history. A search the server ran by itself
// needs no answer, and gets none. Lesson 65.
func TestRestoreToolSearch(t *testing.T) {
	line := func(it codexapi.Item) rollout.Line {
		b, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		return rollout.Line{Type: rollout.ResponseItemLine, Payload: b}
	}
	done, open := modeltest.ToolSearchCall("call_1", `{"query":"refund"}`), modeltest.ToolSearchCall("call_2", `{"query":"parcel"}`)
	found := codexapi.ToolResult(done, codexapi.Result{Tools: []codexapi.Tool{{Type: "function", Name: "refund", Parameters: []byte(`{}`)}}})
	server := codexapi.Item{Type: "tool_search_call", Execution: "server", Arguments: `{"paths":["crm"]}`}
	r := Restore(&rollout.Saved{Lines: []rollout.Line{line(codexapi.UserMessage("退款")), line(done), line(found), line(server), line(open)}})
	if err := modeltest.PairingError(r.items); err != nil {
		t.Errorf("the API refuses the history: %v", err)
	}
	if len(r.items) != 6 || r.Skipped() != 0 {
		t.Fatalf("%d items, %d skipped: %q", len(r.items), r.Skipped(), r.items)
	}
	if last := r.items[5]; last.Type != "tool_search_output" || last.CallID != "call_2" || string(last.Tools) != "[]" {
		t.Errorf("the search left open is answered with %q", last)
	}
	if ts := r.items[2].LoadedTools(); len(ts) != 1 || ts[0].Name != "refund" || !ts[0].DeferLoading {
		t.Errorf("what was found comes back as %+v", ts)
	}
	if got := r.Aborted(); len(got) != 1 || got[0] != "call_2" {
		t.Errorf("Aborted() = %q", got)
	}
}
