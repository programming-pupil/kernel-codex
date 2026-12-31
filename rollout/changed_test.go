package rollout_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/turndiff"
)

func changedLine(t *testing.T, typ string, payload any) rollout.Line {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return rollout.Line{Type: typ, Payload: b}
}

// Turn after turn, what became of each file against what it was at first.
func TestChanged(t *testing.T) {
	turn := func(id string) rollout.Line {
		return changedLine(t, rollout.EventMsgLine, map[string]string{"type": "task_started", "turn_id": id})
	}
	// says is the line for files, "M a", "R b from a".
	says := func(files ...string) rollout.Line {
		d := turndiff.Diff{Root: "/w"}
		for _, f := range files {
			w := strings.Fields(f)
			one := turndiff.File{Status: w[0], Path: w[1]}
			if len(w) > 2 {
				one.From = w[3]
			}
			d.Files = append(d.Files, one)
		}
		return changedLine(t, rollout.EventMsgLine, rollout.ChangedLine("1", d))
	}
	patch := func(id, output string) []rollout.Line {
		call := codexapi.Item{Type: "custom_tool_call", Name: "apply_patch", CallID: id, Input: "x"}
		return []rollout.Line{changedLine(t, rollout.ResponseItemLine, codexapi.Filed(call)),
			changedLine(t, rollout.ResponseItemLine, codexapi.Filed(codexapi.ToolOutput(call, output)))}
	}
	// dropped is the line for turns that were taken back, whose lines are lines.
	dropped := func(lines ...rollout.Line) rollout.Line {
		its := rollout.DroppedChanges(lines)
		if len(its) != 1 {
			t.Fatalf("%d lines for what was taken back", len(its))
		}
		return changedLine(t, its[0].Type, its[0].Payload)
	}
	ok := patch("c1", "Exit code: 0\nOutput:\nSuccess. Updated the following files:\nM a\n")
	bad := patch("c2", "apply_patch verification failed: no such line")
	for _, c := range []struct {
		name   string
		lines  []rollout.Line
		want   string
		untold bool
	}{
		{"nothing", []rollout.Line{turn("1")}, "", false},
		{"the last line of a turn counts", []rollout.Line{turn("1"), says("M a", "M b"), says("M a")}, "/w/a changed", false},
		{"taken back within the turn", []rollout.Line{turn("1"), ok[0], ok[1], says("M a"), says()}, "", false},
		{"every turn counts", []rollout.Line{turn("1"), says("M b"), turn("2"), says("A a"), turn("3"), says("M a")}, "/w/a added; /w/b changed", false},
		{"made and taken away", []rollout.Line{turn("1"), says("A a"), turn("2"), says("D a")}, "", false},
		{"taken away and made again", []rollout.Line{turn("1"), says("D a"), turn("2"), says("A a")}, "/w/a changed", false},
		{"moved, and moved on", []rollout.Line{turn("1"), says("R b from a"), turn("2"), says("R c from b")}, "/w/a deleted; /w/c added", false},
		{"moved back", []rollout.Line{turn("1"), says("R b from a"), turn("2"), says("R a from b")}, "/w/a changed", false},
		{"outside", []rollout.Line{turn("1"), says("M /etc/x")}, "/etc/x changed", false},
		{"from a kcodex before", []rollout.Line{turn("1"), ok[0], ok[1], turn("2"), says("M b")}, "/w/b changed", true},
		{"a patch that did not go in", []rollout.Line{turn("1"), bad[0], bad[1]}, "", false},
		{"taken back", []rollout.Line{turn("1"), says("M a"), dropped(turn("2"), says("M a", "A b"), turn("3"), says("D c"))}, "/w/a changed; /w/b added, dropped; /w/c deleted, dropped", false},
		{"taken back, and gone on", []rollout.Line{turn("1"), dropped(turn("1"), says("A b", "M c")), turn("1"), says("D b"), turn("2"), says("M c")}, "/w/c changed", false},
		{"taken back twice", []rollout.Line{turn("1"), dropped(turn("2"), says("M a"), dropped(turn("3"), says("D a")))}, "/w/a deleted, dropped", false},
		{"taken back, from a kcodex before", []rollout.Line{turn("1"), says("M b"), dropped(turn("2"), ok[0], ok[1])}, "/w/b changed", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			files, untold := rollout.Changed(c.lines)
			var got []string
			for _, f := range files {
				s := fmt.Sprintf("%s %s", f.Path, f.How)
				if f.Dropped {
					s += ", dropped"
				}
				got = append(got, s)
			}
			if s := strings.Join(got, "; "); s != c.want || untold != c.untold {
				t.Errorf("got %q, untold %v; want %q, %v", s, untold, c.want, c.untold)
			}
		})
	}
	if its := rollout.DroppedChanges([]rollout.Line{turn("1"), says("A a"), turn("2"), says("D a")}); its != nil {
		t.Errorf("nothing is changed, and %+v is to be written", its)
	}
}
