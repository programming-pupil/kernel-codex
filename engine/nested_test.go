package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 70: a call that makes calls. The tool batch makes them here, as
// its function says; note runs alone, look may run beside other looks, and
// each takes as many minutes as its arguments say. stubborn does not
// listen to its ctx, and finisher finishes its calls itself, in a minute.

// nestTurn runs a turn whose model calls batch once, then answers. It
// returns what happened, a line for each event of a call, with the minute.
func nestTurn(t *testing.T, ctx context.Context, batch func(ctx context.Context) string, more ...codexapi.Item) (log []string, items []codexapi.Item, err error) {
	t.Helper()
	calls := append([]codexapi.Item{modeltest.Call("call_1", "batch", `{}`)}, more...)
	replies := []modeltest.Reply{modeltest.Calls(calls...)}
	if _, stopped := ctx.Deadline(); !stopped {
		replies = append(replies, modeltest.Answer("好了。"))
	}
	cfg, _ := newTurn(modeltest.New(t, replies...))
	cfg.Parallel = func(tool string) bool { return tool != "note" && tool != "batch" }
	cfg.FinishesOnCancel = func(tool string) bool { return tool == "batch" || tool == "finisher" }
	cfg.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
		if call.Name == "batch" {
			return codexapi.Result{Text: batch(ctx)}, true
		}
		var minutes int
		_, _ = fmt.Sscan(call.Arguments, &minutes)
		stopped := ctx.Done()
		if call.Name == "stubborn" {
			stopped = nil
		}
		select {
		case <-time.After(time.Duration(minutes) * time.Minute):
			return codexapi.Result{Text: call.Name + " done"}, call.Name != "broken"
		case <-stopped:
			if call.Name == "finisher" {
				time.Sleep(time.Minute)
			}
			return codexapi.Result{Text: call.Name + " gave up"}, false
		}
	}
	start := time.Now()
	at := func(format string, args ...any) {
		log = append(log, fmt.Sprintf("%d ", int(time.Since(start).Minutes()))+fmt.Sprintf(format, args...))
	}
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.ToolStarted:
			at("start %s of %q", ev.Call.CallID, ev.Parent)
		case engine.ToolDone:
			at("done %s of %q: %s%s", ev.Call.CallID, ev.Parent, ev.Output, map[bool]string{true: " (aborted)"}[ev.Aborted])
		}
	}
	h := newHistory()
	_, err = engine.RunTurn(ctx, cfg, h, "一次做完")
	return log, h.ForPrompt(), err
}

// ask makes a call, and returns what waits for it.
func ask(ctx context.Context, name string, minutes int) func() (codexapi.Result, bool) {
	wait, err := engine.Nested(ctx, codexapi.Item{Type: "function_call", Name: name, Arguments: fmt.Sprint(minutes)})
	if err != nil {
		return func() (codexapi.Result, bool) { return codexapi.Result{Text: err.Error()}, false }
	}
	return wait
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestNestedCall: a call made by a call is told of like any other, with
// its parent; its result goes to the call that made it, and the history
// has nothing of it. batch runs alone, and holds nothing up: the call the
// model made after it waits, its own do not.
func TestNestedCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, items, err := nestTurn(t, t.Context(), func(ctx context.Context) string {
			a, ok := ask(ctx, "note", 1)()
			b, bad := ask(ctx, "broken", 1)()
			return fmt.Sprintf("%s %v, %s %v", a.Text, ok, b.Text, bad)
		}, modeltest.Call("call_2", "look", "1"))
		if err != nil {
			t.Fatal(err)
		}
		same(t, log,
			`0 start call_1 of ""`,
			`0 start call_1-1 of "call_1"`, `1 done call_1-1 of "call_1": note done`,
			`1 start call_1-2 of "call_1"`, `2 done call_1-2 of "call_1": broken done`,
			`2 done call_1 of "": note done true, broken done false`,
			`2 start call_2 of ""`, `3 done call_2 of "": look done`)
		if got := types(items); got != "message message function_call function_call function_call_output function_call_output message" {
			t.Errorf("the history has %s", got)
		}
	})
}

// TestNestedOrder: the calls of a call wait for each other as the model's
// do: in the order made, note alone, looks side by side.
func TestNestedOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, _, err := nestTurn(t, t.Context(), func(ctx context.Context) string {
			var waits []func() (codexapi.Result, bool)
			for i, name := range []string{"look", "look", "note", "look"} {
				waits = append(waits, ask(ctx, name, 2-i%2))
			}
			for _, wait := range waits {
				wait()
			}
			return "all"
		})
		if err != nil {
			t.Fatal(err)
		}
		same(t, log, `0 start call_1 of ""`,
			`0 start call_1-1 of "call_1"`, `0 start call_1-2 of "call_1"`,
			`1 done call_1-2 of "call_1": look done`, `2 done call_1-1 of "call_1": look done`,
			`2 start call_1-3 of "call_1"`, `4 done call_1-3 of "call_1": note done`,
			`4 start call_1-4 of "call_1"`, `5 done call_1-4 of "call_1": look done`,
			`5 done call_1 of "": all`)
	})
}

// TestNestedAtOnce: twenty at a time are eight at a time.
func TestNestedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, _, err := nestTurn(t, t.Context(), func(ctx context.Context) string {
			var waits []func() (codexapi.Result, bool)
			for range 20 {
				waits = append(waits, ask(ctx, "look", 1))
			}
			for _, wait := range waits {
				wait()
			}
			return "all"
		})
		if err != nil {
			t.Fatal(err)
		}
		running, most := 0, 0
		for _, line := range log {
			if strings.Contains(line, "start call_1-") {
				running++
			} else if strings.Contains(line, "done call_1-") {
				running--
			}
			most = max(most, running)
		}
		if most != engine.NestedAtOnce || !strings.HasPrefix(log[len(log)-1], "3 done call_1 ") {
			t.Errorf("%d ran at once at most, and it ended with %q", most, log[len(log)-1])
		}
	})
}

// TestNestedStopped: the turn is stopped while calls of a call run. Every
// one that started is told to be over before its parent is: one that does
// not listen is left behind, one that finishes itself says its own words;
// one still waiting never starts, and one made afterwards neither. The
// parent hears of them all.
func TestNestedStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		log, items, err := nestTurn(t, ctx, func(ctx context.Context) string {
			waits := []func() (codexapi.Result, bool){ask(ctx, "stubborn", 60), ask(ctx, "finisher", 60), ask(ctx, "note", 60)}
			var said []string
			for _, wait := range waits {
				r, ok := wait()
				said = append(said, fmt.Sprint(r.Text, " ", ok))
			}
			r, _ := ask(ctx, "look", 1)()
			return strings.Join(append(said, r.Text), "; ")
		}, modeltest.Call("call_2", "look", "1"))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		all := "aborted by user after 120.0s false; finisher gave up false; aborted before dispatch false; aborted before dispatch"
		same(t, log, `0 start call_1 of ""`, `0 start call_1-1 of "call_1"`, `0 start call_1-2 of "call_1"`,
			`2 done call_1-1 of "call_1": aborted by user after 120.0s (aborted)`,
			`3 done call_1-2 of "call_1": finisher gave up`,
			`3 done call_1 of "": `+all)
		if got := items[len(items)-2]; got.CallID != "call_1" || got.Output != all {
			t.Errorf("the model reads %q for %s", got.Output, got.CallID)
		}
		time.Sleep(time.Hour) // stubborn's goroutine ends in the bubble
	})
}

// TestNestedOnItsOwnCtx: a call may give its calls less time than it has
// itself. One that did not start by then never does, and the next can.
func TestNestedOnItsOwnCtx(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, _, err := nestTurn(t, t.Context(), func(ctx context.Context) string {
			short, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			first, second, third := ask(short, "note", 60), ask(short, "note", 60), ask(ctx, "note", 1)
			a, _ := first()
			b, _ := second()
			c, ok := third()
			return fmt.Sprint(a.Text, "; ", b.Text, "; ", c.Text, " ", ok)
		})
		if err != nil {
			t.Fatal(err)
		}
		// note gives up at the minute, and the engine says so at the minute:
		// either may be first.
		if !strings.Contains(log[2], `1 done call_1-1 of "call_1": `) {
			t.Error(log[2])
		}
		first := strings.TrimSuffix(strings.TrimPrefix(log[2], `1 done call_1-1 of "call_1": `), " (aborted)")
		same(t, log[3:], `1 start call_1-3 of "call_1"`, `2 done call_1-3 of "call_1": note done`,
			`2 done call_1 of "": `+first+`; aborted before dispatch; note done true`)
	})
}

// TestNoNesting: only a call of the model's makes calls.
func TestNoNesting(t *testing.T) {
	if _, err := engine.Nested(t.Context(), look("call_9")); !errors.Is(err, engine.ErrNoNesting) {
		t.Errorf("outside of a turn: %v", err)
	}
	cfg, _ := newTurn(modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "batch", `{}`)), modeltest.Answer("好了。")))
	cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
		r, _ := ask(ctx, "batch", 1)()
		return r.Text
	}
	h := newHistory()
	if _, err := engine.RunTurn(t.Context(), cfg, h, "一层套一层"); err != nil {
		t.Fatal(err)
	}
	if got := h.ForPrompt()[3].Output; got != engine.ErrNoNesting.Error() {
		t.Errorf("a call of a call of a call: %q", got)
	}
}

// TestNestedLeftRunning: a tool that returns without waiting for the calls
// it made: the turn waits for them, stopped or not, and says when each is
// over.
func TestNestedLeftRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log, _, err := nestTurn(t, t.Context(), func(ctx context.Context) string {
			ask(ctx, "look", 1)
			return "gone"
		})
		if err != nil {
			t.Fatal(err)
		}
		same(t, log, `0 start call_1 of ""`, `0 start call_1-1 of "call_1"`, `0 done call_1 of "": gone`,
			`1 done call_1-1 of "call_1": look done`)
	})
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		log, _, err := nestTurn(t, ctx, func(ctx context.Context) string {
			ask(ctx, "stubborn", 60)
			return "gone"
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		same(t, log, `0 start call_1 of ""`, `0 start call_1-1 of "call_1"`, `0 done call_1 of "": gone`,
			`2 done call_1-1 of "call_1": aborted by user after 120.0s (aborted)`)
		time.Sleep(time.Hour)
	})
}
