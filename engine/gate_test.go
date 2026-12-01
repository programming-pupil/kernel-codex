package engine_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 13's gate: calls to tools that may run alongside others
// (Config.Parallel) run together; any other call runs alone; and calls
// start in the order the model made them.

// look and note are the tools of these tests: look only reads, and may run
// with other looks; note changes the note, so it runs alone.
func look(callID string) codexapi.Item { return modeltest.Call(callID, "look", `{}`) }
func note(callID string) codexapi.Item { return modeltest.Call(callID, "note", `{}`) }

func onlyLook(tool string) bool { return tool == "look" }

// gateTurn returns a turn whose model makes calls in one reply, then
// answers, in the mode given, with run as the tool.
func gateTurn(t *testing.T, mode engine.ProcessMode, run func(codexapi.Item) string, calls ...codexapi.Item) engine.Config {
	m := modeltest.New(t, modeltest.Calls(calls...), modeltest.Answer("好了。"))
	cfg, _ := newTurn(m)
	cfg.Process = mode
	cfg.Parallel = onlyLook
	cfg.RunTool = func(_ context.Context, call codexapi.Item) string { return run(call) }
	return cfg
}

var modes = []engine.ProcessMode{engine.AfterComplete, engine.Streaming}

// TestParallelRunTogether: three looks in one reply run at the same time.
// Each waits until all three are running, and says so; one that ran alone
// would wait 2s, and say "alone". Codex tests its parallel tools the same
// way, with a barrier (test_sync_tool).
func TestParallelRunTogether(t *testing.T) {
	for _, mode := range modes {
		t.Run(mode.String(), func(t *testing.T) {
			var wg sync.WaitGroup
			wg.Add(3)
			all := make(chan struct{})
			go func() { wg.Wait(); close(all) }()
			cfg := gateTurn(t, mode, func(codexapi.Item) string {
				wg.Done()
				select {
				case <-all:
					return "together"
				case <-time.After(2 * time.Second):
					return "alone"
				}
			}, look("call_1"), look("call_2"), look("call_3"))
			h := newHistory()
			if _, err := engine.RunTurn(context.Background(), cfg, h, "三处一起看。"); err != nil {
				t.Fatal(err)
			}
			for _, it := range h.ForPrompt() {
				if it.Type == "function_call_output" && it.Output != "together" {
					t.Errorf("%s: %s", it.CallID, it.Output)
				}
			}
		})
	}
}

// TestAloneRunsAlone: look, note, look, look, note. A note waits until
// nothing runs, and nothing starts while it runs; the two looks between
// the notes run together. The log says when each call starts and ends.
func TestAloneRunsAlone(t *testing.T) {
	for _, mode := range modes {
		t.Run(mode.String(), func(t *testing.T) {
			var mu sync.Mutex
			var log []string
			var running atomic.Int32
			together := make(chan struct{}, 2) // call_3 and call_4 meet here
			cfg := gateTurn(t, mode, func(call codexapi.Item) string {
				mu.Lock()
				log = append(log, "+"+call.CallID)
				mu.Unlock()
				n := running.Add(1)
				defer running.Add(-1)
				if call.Name == "note" && n != 1 {
					t.Errorf("%s ran with %d others", call.CallID, n-1)
				}
				if call.CallID == "call_3" || call.CallID == "call_4" {
					together <- struct{}{}
					for len(together) < 2 { // wait for the other
						time.Sleep(time.Millisecond)
					}
				}
				time.Sleep(10 * time.Millisecond)
				mu.Lock()
				log = append(log, "-"+call.CallID)
				mu.Unlock()
				return "ok"
			}, look("call_1"), note("call_2"), look("call_3"), look("call_4"), note("call_5"))
			var started []string
			cfg.Notify = func(ev engine.Event) {
				if ev, ok := ev.(engine.ToolStarted); ok {
					started = append(started, ev.Call.CallID)
				}
			}
			if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "看看，记下。"); err != nil {
				t.Fatal(err)
			}
			if want := []string{"call_1", "call_2", "call_3", "call_4", "call_5"}; !slices.Equal(started, want) {
				t.Errorf("started %q, want %q", started, want)
			}
			// Each pair: the first happens before the second.
			at := map[string]int{}
			for i, e := range log {
				at[e] = i
			}
			for _, p := range [][2]string{
				{"-call_1", "+call_2"}, {"-call_2", "+call_3"}, {"-call_2", "+call_4"}, // a note waits for all before it
				{"+call_3", "-call_4"}, {"+call_4", "-call_3"}, // the two looks overlap
				{"-call_3", "+call_5"}, {"-call_4", "+call_5"},
			} {
				if at[p[0]] > at[p[1]] {
					t.Errorf("%s came after %s: %q", p[0], p[1], log)
				}
			}
		})
	}
}

// TestAloneInCallOrder: six notes in one reply, each adding its number to
// the note, read and written back with a pause between (no lock: the gate
// is the lock). They must run one at a time, in the order of the calls:
// the note ends up "123456", a hundred times out of a hundred. Run it with
// -race: two notes at once would be a data race.
func TestAloneInCallOrder(t *testing.T) {
	for _, mode := range modes {
		t.Run(mode.String(), func(t *testing.T) {
			for i := 0; i < 100; i++ {
				text := ""
				cfg := gateTurn(t, mode, func(call codexapi.Item) string {
					was := text
					time.Sleep(10 * time.Microsecond)
					text = was + strings.TrimPrefix(call.CallID, "call_")
					return "ok"
				}, note("call_1"), note("call_2"), note("call_3"), note("call_4"), note("call_5"), note("call_6"))
				if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "记六笔。"); err != nil {
					t.Fatal(err)
				}
				if text != "123456" {
					t.Fatalf("run %d: the note is %q, want 123456", i+1, text)
				}
			}
		})
	}
}

// TestParallelResultsInCallOrder: three looks finish in reverse order. Each
// is reported done as it finishes, but the results go into the history in
// the order of the calls.
func TestParallelResultsInCallOrder(t *testing.T) {
	for _, mode := range modes {
		t.Run(mode.String(), func(t *testing.T) {
			wait := map[string]time.Duration{"call_1": 60 * time.Millisecond, "call_2": 30 * time.Millisecond, "call_3": 0}
			cfg := gateTurn(t, mode, func(call codexapi.Item) string {
				time.Sleep(wait[call.CallID])
				return "saw " + call.CallID
			}, look("call_1"), look("call_2"), look("call_3"))
			var done []string
			cfg.Notify = func(ev engine.Event) {
				if ev, ok := ev.(engine.ToolDone); ok {
					done = append(done, ev.Call.CallID)
				}
			}
			h := newHistory()
			if _, err := engine.RunTurn(context.Background(), cfg, h, "三处一起看。"); err != nil {
				t.Fatal(err)
			}
			if want := []string{"call_3", "call_2", "call_1"}; !slices.Equal(done, want) {
				t.Errorf("done %q, want %q", done, want)
			}
			var got []string
			for _, it := range h.ForPrompt() {
				if it.Type == "function_call_output" {
					got = append(got, fmt.Sprintf("%s=%s", it.CallID, it.Output))
				}
			}
			if want := []string{"call_1=saw call_1", "call_2=saw call_2", "call_3=saw call_3"}; !slices.Equal(got, want) {
				t.Errorf("results %q, want %q", got, want)
			}
		})
	}
}
