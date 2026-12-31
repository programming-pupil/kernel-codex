package session

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 101: what tools returned long ago gives way to a few lines.

// page is what lookup returns for q, of about 1,000 tokens: no two are the same.
func page(q string) string {
	return "页 " + q + "\n" + strings.Repeat("2031-05-06T07:00:00 a.go:12: a\n", 60) + "完 " + q
}

// TestRestoreShortened: a line of the file that cannot be gone by is skipped, and the
// conversation is what it was; one for a call that is not there does nothing.
func TestRestoreShortened(t *testing.T) {
	call := modeltest.Call("c1", "lookup", "{}")
	out := codexapi.ToolOutput(call, page("1"))
	other := codexapi.FunctionCallOutput("c9", "x")
	for _, tt := range []struct {
		name    string
		payload any
		want    string
		skipped int
	}{
		{"as it is written", rollout.ShortenedTo([]codexapi.Item{codexapi.ToolOutput(call, "短")}, 5).Payload, "短", 0},
		{"another call's", rollout.ShortenedTo([]codexapi.Item{other}, 0).Payload, page("1"), 0},
		{"none", rollout.ShortenedTo(nil, 5).Payload, page("1"), 1},
		{"a message among them", rollout.ShortenedTo([]codexapi.Item{codexapi.ToolOutput(call, "短"), codexapi.UserMessage("一")}, 5).Payload, page("1"), 1},
		{"more than there were", map[string]any{"outputs": []any{codexapi.Filed(codexapi.ToolOutput(call, "短"))}, "tokens": -5}, page("1"), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(tt.payload)
			if err != nil {
				t.Fatal(err)
			}
			lines := []rollout.Line{{Type: rollout.ShortenedLine, Payload: b}}
			for _, it := range slices.Backward([]codexapi.Item{codexapi.UserMessage("一"), call, out}) {
				b, err := json.Marshal(filed(it).Payload)
				if err != nil {
					t.Fatal(err)
				}
				lines = slices.Insert(lines, 0, rollout.Line{Type: rollout.ResponseItemLine, Payload: b})
			}
			r := Restore(&rollout.Saved{Lines: lines})
			if got := r.items[2].Output; got != tt.want || r.skipped != tt.skipped || len(r.items) != 3 {
				t.Errorf("%.40q, %d skipped", got, r.skipped)
			}
		})
	}
}
