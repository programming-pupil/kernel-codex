package tools_test

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 73: what the model reads of the store.

// TestStoreAcrossCalls: a script loads what an earlier one stored, in a call
// before or a turn before, over or not, failed or stopped; and the model
// reads what there is.
func TestStoreAcrossCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		w.exec(`store("orders", [1, 2, 3]); store("n", 3)`, 0, completed+`Stored for later scripts: "orders" (7 B), "n" (1 B)`)
		w.exec(`text(load("orders").length + load("n"))`, 0, completed+"6")
		w.exec(`store("n", 4); throw "enough"`, 0, failed+"Script error:\nenough\nStored for later scripts: \"n\" (1 B)")
		w.exec(`store("n", 5); await tools.work({min: 60})`, 11*time.Second,
			"Script running with cell ID 4\nWall time T\nOutput:\n(Nothing new is shown.)\nCalls it has made so far: work\nOf those, not over yet: work\nStored for later scripts: \"n\" (1 B)")
		w.exec(`return load("n")`, 0, completed+"5")
		w.wait(`{"cell_id":"4","terminate":true}`, 0, "Script terminated\nWall time T\nOutput:\nCalls it had made, which are not undone: work (1 failed)\n"+
			"Calls still running then:\n- work failed: stopped after 11.0s: the script was stopped")
		w.exec(`return load("n")`, 0, completed+"5")
	})
}

// TestStoreMissedSaid: a key that has nothing is said, with what there is;
// after a session was resumed, that what there was is gone.
func TestStoreMissedSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorkshop(t, tools.NewCells(0))
		w.exec(`text((load("orders") ?? []).length)`, 0, completed+"0\n"+`load found nothing under "orders", and gave the script undefined. Nothing is stored.`)
		w.exec(`for (let i = 0; i < 12; i++) store("k" + i, "x".repeat(i))`, 0,
			completed+`Stored for later scripts: "k0" (2 B), "k1" (3 B), "k2" (4 B), "k3" (5 B), "k4" (6 B), "k5" (7 B), "k6" (8 B), "k7" (9 B), "k8" (10 B), "k9" (11 B), 2 more`)
		w.exec(`load("K1"); load("K" + "2".repeat(300))`, 0, completed+
			`load found nothing under "K1", "K`+strings.Repeat("2", 199)+`…", and gave the script undefined. There is: "k11" (13 B), "k10" (12 B), "k9" (11 B), "k8" (10 B), "k7" (9 B), "k6" (8 B), "k5" (7 B), "k4" (6 B), "k3" (5 B), "k2" (4 B), 2 more.`)
	})
	const gone = " What was stored before this session was resumed, or forked, is gone: get it anew."
	script := codexapi.Item{Type: "function_call", CallID: "a", Name: "exec", Arguments: `{"code":"store('orders', 1)"}`}
	other := codexapi.Item{Type: "function_call", CallID: "b", Name: "add_note", Arguments: `{}`}
	for _, tc := range []struct {
		before []codexapi.Item
		want   string
	}{
		{nil, ""},
		{[]codexapi.Item{other, codexapi.ToolOutput(other, "exec")}, ""},
		{[]codexapi.Item{script, codexapi.ToolOutput(script, completed)}, gone},
	} {
		synctest.Test(t, func(t *testing.T) {
			w := newWorkshop(t, tools.CellsAfter(tc.before))
			w.exec(`load("orders")`, 0, completed+`load found nothing under "orders", and gave the script undefined. Nothing is stored.`+tc.want)
		})
	}
}

// TestStoreWithoutWait: a session whose model has no wait keeps what its
// scripts store all the same; and exec outside of a session has a store that
// lasts as long as the script.
func TestStoreWithoutWait(t *testing.T) {
	reg := tools.MustRegistry(tools.CodeMode(), tools.CurrTime())
	run := func(cells *tools.Cells, source string) (out string) {
		call := codexapi.Item{Type: "custom_tool_call", CallID: "x", Name: "exec", Input: source}
		cfg := engine.Config{Model: modeltest.New(t, modeltest.Calls(call), modeltest.Answer("好了。")), ModelName: "fake",
			Tools: reg.Specs(), RunOutput: reg.RunOutput, MakesCalls: reg.MakesCalls,
			Notify: func(ev engine.Event) {
				if d, ok := ev.(engine.ToolDone); ok {
					out = d.Output
				}
			}}
		turn := tools.Turn{Scriptable: reg.Specs(), Nested: engine.Nested, Cells: cells}
		if _, err := engine.RunTurn(tools.WithTurn(t.Context(), turn), cfg, &history.History{}, "做"); err != nil {
			t.Fatal(err)
		}
		return out
	}
	cells := tools.NewCells(0)
	reads(t, codexapi.Result{Text: run(cells, `store("a", 1)`)}, completed+`Stored for later scripts: "a" (1 B)`)
	reads(t, codexapi.Result{Text: run(cells, `return load("a")`)}, completed+"1")
	reads(t, codexapi.Result{Text: run(nil, `store("a", 1); text(load("a")); load("b")`)},
		completed+"1\nStored for later scripts: \"a\" (1 B)\nload found nothing under \"b\", and gave the script undefined.")
}
