package rollout

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
)

// Lesson 110: each decision is a line, and reads back with what it was about,
// though the question and the answer are far apart, or one of them is missing.
func TestApprovals(t *testing.T) {
	r := approval.Request{Kind: approval.Command, Tool: "exec_command", Text: "rm -rf dist\r", Dir: "/w", Reason: "旧的", Runs: []approval.File{{Path: "/w/x", Sum: "1"}}}
	other := approval.Request{Kind: approval.Keys, Tool: "write_stdin", Text: "y"}
	var lines []Line
	at := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	add := func(it Item) {
		b, err := json.Marshal(it.Payload)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, Line{Timestamp: at.Format(time.RFC3339Nano), Type: it.Type, Payload: b})
		at = at.Add(time.Minute)
	}
	add(ApprovalRequested("1", "c1#1", "c1", r))
	add(ApprovalRequested("1", "c2#2", "c2", other))
	add(ApprovalResolved("1", "", "c3", r, approval.Answer{Decision: approval.Denied, By: approval.ByPolicy}))
	add(ApprovalResolved("1", "c1#1", "c1", r, approval.Answer{Decision: approval.Denied, By: approval.ByUser, Note: "留着", After: 2 * time.Minute}))
	lines = append(lines, Line{Type: EventMsgLine, Payload: json.RawMessage(`{"type":"approval_resolved","id":"c9#9"}`)}, Line{Type: ResponseItemLine, Payload: json.RawMessage(`{}`)}, Line{Type: EventMsgLine, Payload: json.RawMessage(`[]`)})
	got := Approvals(lines)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	a := got[0]
	if a.CallID != "c1" || !a.Request.Is(approval.Request{Kind: r.Kind, Tool: r.Tool, Text: r.Text, Dir: r.Dir, Runs: r.Runs}) || a.Request.Reason != "旧的" ||
		a.Decision != approval.Denied || a.By != approval.ByUser || a.Note != "留着" || a.After != 2*time.Minute || a.Decided.Sub(a.Asked) != 3*time.Minute {
		t.Errorf("%+v", a)
	}
	if a := got[1]; a.CallID != "c2" || a.Asked.IsZero() || !a.Decided.IsZero() || a.Decision != "" {
		t.Errorf("nobody answered: %+v", a)
	}
	if a := got[2]; a.CallID != "c3" || !a.Asked.IsZero() || a.By != approval.ByPolicy || a.Request.Text != r.Text {
		t.Errorf("nobody was asked: %+v", a)
	}
}

// A rollback drops the turn, and not who let what run in it: when it was, what it
// was about, and that the turn is gone. Rolled back again, it is still there, once.
func TestDroppedApprovals(t *testing.T) {
	r := approval.Request{Kind: approval.Command, Tool: "exec_command", Text: "touch a"}
	at := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	line := func(it Item) Line {
		b, err := json.Marshal(it.Payload)
		if err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
		return Line{Timestamp: at.Format(time.RFC3339Nano), Type: it.Type, Payload: b}
	}
	yes := approval.Answer{Decision: approval.Approved, By: approval.ByUser, After: 30 * time.Second}
	lines := []Line{
		line(ApprovalRequested("1", "c1#1", "c1", r)), line(ApprovalResolved("1", "c1#1", "c1", r, yes)),
		line(ApprovalRequested("1", "s-1#2", "s-1", r)), // of a script that runs on
		{Type: EventMsgLine, Payload: json.RawMessage(`{"type":"task_started","turn_id":"2"}`)},
		line(ApprovalResolved("1", "s-1#2", "s-1", r, yes)),
		line(ApprovalRequested("2", "c2#3", "c2", r)), line(ApprovalResolved("2", "c2#3", "c2", r, approval.Answer{Decision: approval.Denied, By: approval.ByUser, Note: "不"})),
		line(ApprovalResolved("2", "", "c3", r, approval.Answer{Decision: approval.Approved, By: approval.BySession})),
		line(ApprovalRequested("2", "c4#4", "c4", r)),
	}
	all := Approvals(lines)
	for _, n := range []int{3, 0} {
		kept := lines[:n:n]
		for _, it := range DroppedApprovals(lines, n) {
			kept = append(kept, line(it))
		}
		got := Approvals(kept)
		if len(got) != 4 {
			t.Fatalf("from %d on: %+v", n, got)
		}
		for i, g := range got {
			w := all[i]
			if g.CallID != w.CallID || !g.Request.Is(w.Request) || g.Answer != w.Answer || !g.Decided.Equal(w.Decided) || g.TurnID != w.TurnID {
				t.Errorf("from %d on: %+v, want %+v", n, g, w)
			}
			if dropped := i >= 2 || n == 0; g.Dropped != dropped {
				t.Errorf("from %d on: %s: dropped %v", n, g.CallID, g.Dropped)
			}
		}
		lines = kept
	}
}
