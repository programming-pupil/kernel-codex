package kcodex_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 99: a script goes on when the call that started it is gone, and what it says
// reaches the model all the same.

// TestNotifyAfterSummary: the conversation is made short while the script works. It has
// something to say before the next turn starts, and once more while that waits for it:
// the one comes by itself, the other in the answer to wait. The user's program hears
// both.
func TestNotifyAfterSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBenchOf(t, kcodex.Config{}, nil, taking(t,
			modeltest.Calls(script("a", says)), modeltest.Answer("在跑了。"+wordy),
			modeltest.Answer(summary),
			modeltest.Calls(waitCall("w", `{"cell_id":"1","yield_time_ms":300000}`)), modeltest.Answer("都好了。")))
		b.must(1)
		if _, err := b.s.Compact(t.Context(), "", nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour) // its first call is done by then, and "half" said
		var heard []string
		if _, err := b.s.Run(t.Context(), "第 2 轮", func(ev kcodex.Event) {
			if ev, ok := ev.(kcodex.InputRecorded); ok {
				heard = append(heard, short(ev.Item))
			}
		}); err != nil {
			t.Fatal(err)
		}
		b.asked(4, "user: <conversation_summary>", "function_call_output", ": script 1 says half", "user: 第 2 轮")
		if len(heard) == 0 || heard[0] != ": script 1 says half" {
			t.Errorf("the program heard %q", heard)
		}
		b.asked(5, "calls w", "w: Script completed")
	})
}

// TestNotifyWithinTurnAfterSummary: a big result has the turn made short. What the
// script said meanwhile waited for the next request, and is in it; what it says later
// in the turn comes too.
func TestNotifyWithinTurnAfterSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := kcodex.Config{Tools: []kcodex.Tool{big()}}
		cfg.ModelOverrides.ContextWindow = 6_000
		b := newBenchOf(t, cfg, nil, taking(t,
			modeltest.Calls(script("a", says)), modeltest.Calls(modeltest.Call("big", "big", `{}`)), // which runs alone: after the script's first call
			modeltest.Answer(summary),
			modeltest.Calls(modeltest.Call("b", "work", `{"minutes":8}`)), modeltest.Answer("都好了。")))
		b.must(1)
		b.asked(4, "user: <conversation_summary>", "function_call_output", ": script 1 says half")
		b.asked(5, ": script 1 says half", "calls b", "b: worked", ": script 1 says all")
	})
}
