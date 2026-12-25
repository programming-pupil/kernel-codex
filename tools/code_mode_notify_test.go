package tools_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 73: notify, for exec and wait.

// TestNotifyHandsBack: a call that waits for the script returns with what it
// says, a moment later. Nobody waits: it goes to OnNotice, of the call that started
// the script, whichever asked last.
func TestNotifyHandsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cells := tools.NewCells(2)
		var mu sync.Mutex
		var out []codexapi.Item
		cells.OnNotice(func(it codexapi.Item) {
			mu.Lock()
			defer mu.Unlock()
			out = append(out, it)
		})
		w := newWorkshop(t, cells)
		const moment = 20 * time.Millisecond // it may have been its last word
		w.exec(`await tools.work({min: 0.1}); notify("one"); await tools.work({min: 1}); notify({two: 2}); await tools.work({min: 1}); for (let i = 0; i < 20; i++) notify("n" + i)`,
			6*time.Second+moment, "Script running with cell ID 3\nWall time T\nOutput:\none\nCalls it has made so far: work ×2\nOf those, not over yet: work")
		w.wait(`{"cell_id":"3","yield_time_ms":300000}`, time.Minute,
			"Script running with cell ID 3\nWall time T\nOutput:\n{\"two\":2}\nCalls it has made so far: work ×3\nOf those, not over yet: work")
		w.wait(`{"cell_id":"3","yield_time_ms":5000}`, 5*time.Second,
			"Script running with cell ID 3\nWall time T\nOutput:\n(Nothing new is shown.)\nCalls it has made so far: work ×3\nOf those, not over yet: work")
		time.Sleep(time.Hour)
		var want []codexapi.Item
		for i := range 18 {
			want = append(want, codexapi.ScriptNotice(codexapi.Item{Type: "custom_tool_call", CallID: "x"}, 3, fmt.Sprintf("n%d", i)))
		}
		mu.Lock()
		defer mu.Unlock()
		if !slices.EqualFunc(out, want, func(a, b codexapi.Item) bool { return a.Type == b.Type && a.CallID == b.CallID && a.Output == b.Output }) {
			t.Errorf("went out: %+v", out)
		}
		w.wait(`{"cell_id":"3"}`, 0, completed+"n18\nn19\n(notify() reaches you at once twenty times a script; 2 more are above, like text().)")
	})
}

// TestNotifyTold: exec tells of notify only where a script runs on: without
// wait it says nothing that text() does not.
func TestNotifyTold(t *testing.T) {
	for _, wait := range []bool{false, true} {
		ts := []tools.Tool{tools.CodeMode(), tools.CurrTime()}
		if wait {
			ts = append(ts, tools.CodeModeWait())
		}
		specs := tools.MustRegistry(ts...).Specs()
		only := tools.OnlyScripts(slices.Clone(specs), nil, func(string) bool { return false })
		for _, got := range []string{tools.ForScripts(slices.Clone(specs), nil)[0].Description, only[0].Description} {
			if strings.Contains(got, "\n- notify(value)") != wait || strings.Count(got, "store(key, value)") != 1 {
				t.Errorf("with wait %v, exec says\n%s", wait, got)
			}
		}
	}
}
