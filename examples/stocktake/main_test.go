package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

const script = `const shelves = await tools.list_shelves({});
await Promise.all(shelves.map(async shelf => {
  const s = await tools.count_shelf({shelf});
  if (s.booked !== s.counted) text(shelf + ": " + (s.counted - s.booked));
}));
text("all " + shelves.length + " counted");`

// TestStocktake: forty shelves, eight at a time, two seconds each: ten
// seconds, and exec returns when all is done, a second of grace later at
// most. At three seconds each it hands back, and wait gets the rest; the
// words said meanwhile come first.
func TestStocktake(t *testing.T) {
	exec := modeltest.Calls(modeltest.CustomCall("c1", "exec", script))
	wait := modeltest.Calls(modeltest.Call("c2", "wait", `{"cell_id":"1"}`))
	answer := modeltest.Answer("四个货架对不上。")
	for _, tc := range []struct {
		name    string
		wait    bool
		shelf   time.Duration
		say     string
		replies []modeltest.Reply
		want    []string
	}{
		{"over in time", true, 2 * time.Second, "", []modeltest.Reply{exec, answer},
			[]string{" 10.0s the model reads, 40 shelves counted by now:\n       Script completed\n", "\n       all 40 counted\n", "\n2 requests, 40 shelves counted: "}},
		{"hands back", true, 3 * time.Second, "", []modeltest.Reply{exec, wait, answer},
			[]string{" 11.0s the model reads, 24 shelves counted by now:\n       Script running with cell ID 1\n", "\n       A-07: -2\n       B-03: 1\n       C-04: -5\n",
				" 15.0s the model reads, 40 shelves counted by now:\n       Script completed\n       Wall time 4.0 seconds\n       Output:\n       D-10: -1\n       all 40 counted\n"}},
		{"you say something", true, 3 * time.Second, "7s C 排呢？", []modeltest.Reply{exec, wait, answer},
			[]string{"  7.0s you: C 排呢？\n  7.0s the model reads, 16 shelves counted by now:\n", " 15.0s the model reads, 40 shelves counted by now:\n"}},
		{"no wait", false, 3 * time.Second, "7s C 排呢？", []modeltest.Reply{exec, answer},
			[]string{" 15.0s the model reads, 40 shelves counted by now:\n       Script completed\n"}},
		{"gone before it is over", true, time.Minute, "", []modeltest.Reply{exec, answer}, []string{"scripts still running, and stopped now: [1]\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				after, words, err := steer(tc.say)
				if err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				cfg := kcodex.Config{Model: modeltest.New(t, tc.replies...), ModelName: "gpt-6-luna", ToolMode: kcodex.ToolModeCodeMode}
				if err := run(t.Context(), cfg, &out, tc.wait, tc.shelf, after, words); err != nil {
					t.Fatal(err)
				}
				for _, want := range tc.want {
					if !strings.Contains(out.String(), want) {
						t.Errorf("no %q in\n%s", want, out.String())
					}
				}
			})
		})
	}
}
