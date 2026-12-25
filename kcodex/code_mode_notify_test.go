package kcodex_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 73: what a script says while nobody waits for it (notify) reaches
// the model once, behind what it has read by then, and as a tool's words.

// short is it in one line.
func short(it codexapi.Item) string {
	if cell, text, ok := it.Notice(); ok {
		return fmt.Sprintf("%s: script %d says %s", it.CallID, cell, text)
	}
	first := func(s string) string { s, _, _ = strings.Cut(s, "\n"); return s }
	switch {
	case it.IsToolCall():
		return "calls " + it.CallID
	case it.IsToolOutput():
		return it.CallID + ": " + first(it.Result().String())
	case len(it.Content) > 0:
		return it.Role + ": " + first(it.Content[0].Text)
	}
	return it.Type
}

// asked checks how the input of request n ends, the first being 1.
func (b *bench) asked(n int, want ...string) {
	b.t.Helper()
	ps := b.m.Prompts()
	if n > len(ps) {
		b.t.Fatalf("%d requests, want %d", len(ps), n)
	}
	var got []string
	for _, it := range ps[n-1].Input {
		got = append(got, short(it))
	}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		b.t.Errorf("request %d is\n%s\nwant it to end in\n%s", n, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// plainBench is a session with ts, exec and wait, and no other tools.
func plainBench(t *testing.T, m *modeltest.Model, name string, ts ...kcodex.Tool) *bench {
	t.Helper()
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: name, ToolMode: kcodex.ToolModeCodeMode,
		Tools: append(ts, kcodex.CurrTime(), kcodex.CodeMode(), kcodex.CodeModeWait())})
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, m: m, s: a.Start(t.Context()), start: time.Now()}
	t.Cleanup(func() {
		if err := b.s.Close(); err != nil {
			t.Error(err)
		}
	})
	return b
}

// says is a script that hands back at once, and has something to say at 5
// minutes and at 10.
const says = `yield_control(); await tools.work({minutes: 5}); notify("half"); await tools.work({minutes: 5}); notify("all")`

// TestNotifyWhileTurnRuns: the model is at something else. What the script
// says goes into the next request, after the results of the calls; it does
// not cut short the reply on its way, and a turn whose answer it comes with
// goes on, once more.
func TestNotifyWhileTurnRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", says)),
			modeltest.Calls(modeltest.Call("b", "work", `{"minutes":8}`)),
			modeltest.Answer("还差一半。").Hold(0, g), // on its way from 8 to 12
			modeltest.Answer("都好了。"))
		time.AfterFunc(12*time.Minute, g.Open)
		var last string
		r, err := b.s.Run(t.Context(), "第 1 轮", func(ev kcodex.Event) {
			if ev, ok := ev.(kcodex.InputRecorded); ok {
				last = short(ev.Item)
			}
		})
		if err != nil || r.LastMessage != "都好了。" || r.Requests != 4 {
			t.Fatalf("%+v, %v", r, err)
		}
		b.asked(3, "calls a", "a: Script running with cell ID 1", "calls b", "b: worked", "a: script 1 says half")
		b.asked(4, "a: script 1 says half", "assistant: 还差一半。", "a: script 1 says all")
		if last != "a: script 1 says all" || time.Since(b.start) != 12*time.Minute {
			t.Errorf("InputRecorded last had %q, after %v", last, time.Since(b.start))
		}
	})
}

// taking is a model that takes a second over each reply. A script starts no
// call once the turn is over (Lesson 72): a model that answered in no time
// could end the turn before the script got to its first one.
func taking(t *testing.T, replies ...modeltest.Reply) *modeltest.Model {
	return modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		time.Sleep(time.Second)
		if n > len(replies) {
			t.Errorf("request %d, want %d", n, len(replies))
			return modeltest.Answer("")
		}
		return replies[n-1]
	})
}

// TestNotifyBetweenTurns: no turn runs. None is started for it; the next one
// has it, before what the user says then.
func TestNotifyBetweenTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBenchOf(t, kcodex.Config{}, nil, taking(t,
			modeltest.Calls(script("a", says)), modeltest.Answer("在跑了。"), modeltest.Answer("跑了一半。"), modeltest.Answer("都好了。")))
		b.must(1)
		time.Sleep(time.Hour)
		if n := len(b.m.Prompts()); n != 2 {
			t.Errorf("%d requests after an hour, want 2", n)
		}
		b.must(2) // its second call starts with this turn, and is over after it
		b.asked(3, "a: Script running with cell ID 1", "assistant: 在跑了。", "a: script 1 says half", "user: 第 2 轮")
		time.Sleep(time.Hour)
		b.must(3)
		b.asked(4, "assistant: 跑了一半。", "a: script 1 says all", "user: 第 3 轮")
	})
}

// TestNotifyWakes: the model waits for one script, and another has something
// to say: the call returns, and the model reads both. The same with
// clock.sleep.
func TestNotifyWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", says)), modeltest.Calls(script("b", `yield_control(); await tools.work({minutes: 60})`)),
			modeltest.Calls(waitCall("c", `{"cell_id":"2","yield_time_ms":300000}`)), modeltest.Calls(waitCall("d", `{"cell_id":"2","yield_time_ms":300000}`)),
			modeltest.Answer("好。"))
		b.must(1)
		b.asked(5, "c: Script running with cell ID 2", "a: script 1 says half", "calls d", "d: Script running with cell ID 2", "a: script 1 says all")
		if took := time.Since(b.start); took != 10*time.Minute {
			t.Errorf("the turn took %v, want 10 minutes: each call to return when the script speaks", took)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t,
			modeltest.Calls(codexapi.Item{Type: "custom_tool_call", CallID: "a", Name: "exec", Input: `yield_control(); await new Promise(f => setTimeout(f, 60000)); notify("now")`}),
			modeltest.Calls(codexapi.Item{Type: "function_call", CallID: "b", Namespace: "clock", Name: "sleep", Arguments: `{"duration_ms":3600000}`}),
			modeltest.Answer("好。"))
		b := plainBench(t, m, "gpt-6-luna", kcodex.Sleep())
		b.must(1)
		b.asked(3, "calls b", "b: Wall time: 60.0000 seconds", "a: script 1 says now")
	})
}

// TestNotifyStopped: the user stops the turn before the model has read what
// a script said. The script is stopped too, and nobody says it again: it is
// in the history, before the marker. What the user typed to the turn is not,
// as ever.
func TestNotifyStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", says)), modeltest.Calls(modeltest.Call("b", "work", `{"minutes":9}`)), modeltest.Answer("好。"))
		ctx, cancel := context.WithTimeout(t.Context(), 7*time.Minute)
		defer cancel()
		time.AfterFunc(6*time.Minute, func() {
			if err := b.s.Steer(t.Context(), "快点"); err != nil {
				t.Error(err)
			}
		})
		if err := b.run(1, ctx); !errors.Is(err, kcodex.ErrInterrupted) {
			t.Fatal(err)
		}
		b.must(2)
		b.asked(3, "a: Script running with cell ID 1", "calls b", "b: aborted by user after 420.0s", "a: script 1 says half", "user: <turn_aborted>", "user: 第 2 轮")
	})
}

// TestNotifyKept: the session is closed before the next turn. What the
// script said is in its file, for whoever goes on from there; and the next
// script gets an ID of its own, though nothing else in the history says that
// there was a script.
func TestNotifyKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := newBenchOf(t, kcodex.Config{SessionsDir: dir}, nil, taking(t, modeltest.Calls(script("a", says)), modeltest.Answer("在跑了。")))
		b.must(1)
		time.Sleep(time.Hour)
		if err := b.s.Close(); err != nil {
			t.Fatal(err)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*", "*.jsonl"))
		if len(files) != 1 {
			t.Fatalf("session files: %q", files)
		}
		saved, err := rollout.Open(files[0], rollout.LockDir(dir))
		if err != nil {
			t.Fatal(err)
		}
		b = newBench(t, kcodex.Config{SessionsDir: dir}, func(a *kcodex.Agent) (*kcodex.Session, error) { return a.Resume(t.Context(), saved) },
			modeltest.Calls(script("b", `load("k"); yield_control(); await tools.work({minutes: 1})`)), modeltest.Answer("好。"))
		b.must(2)
		b.asked(1, "assistant: 在跑了。", "a: script 1 says half", "user: 第 2 轮")
		b.asked(2, "calls b", "b: Script running with cell ID 2")
	})
}

// TestNotifySuspended: the process is told to exit while the turn runs. The
// turn is left open, to be gone on with, and what the script had said is in
// the file with it.
func TestNotifySuspended(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := newBench(t, kcodex.Config{SessionsDir: dir}, nil,
			modeltest.Calls(script("a", says)), modeltest.Calls(modeltest.Call("b", "work", `{"minutes":9}`)))
		closed := make(chan struct{}) // the file is, once Suspend returns: Run returns before that
		time.AfterFunc(7*time.Minute, func() {
			defer close(closed)
			if id, err := b.s.Suspend(t.Context()); err != nil || id == "" {
				t.Errorf("Suspend: %q, %v", id, err)
			}
		})
		if err := b.run(1, t.Context()); !errors.Is(err, kcodex.ErrSuspended) {
			t.Fatal(err)
		}
		<-closed
		files, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*", "*.jsonl"))
		saved, err := rollout.Open(files[0], rollout.LockDir(dir))
		if err != nil {
			t.Fatal(err)
		}
		b = newBench(t, kcodex.Config{SessionsDir: dir}, func(a *kcodex.Agent) (*kcodex.Session, error) { return a.Resume(t.Context(), saved) },
			modeltest.Answer("好。"))
		b.must(2)
		b.asked(1, "a: Script running with cell ID 1", "calls b", "b: aborted by user after 420.0s", "a: script 1 says half", "user: 第 2 轮")
	})
}

// TestNotifyEnds: a script that says something every minute, for ever, to a
// model that takes two to answer. There is always something new, so the turn
// does not end; but a script may speak only so often, and then it does.
func TestNotifyEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBenchOf(t, kcodex.Config{}, nil, modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
			if n == 1 {
				return modeltest.Calls(script("a", `yield_control(); for (;;) { await tools.work({minutes: 1}); notify("again") }`))
			}
			time.Sleep(2 * time.Minute)
			return modeltest.Answer("嗯。")
		}))
		b.must(1)
		if n, took := len(b.m.Prompts()), time.Since(b.start); n < 10 || n > 13 || took > 25*time.Minute {
			t.Errorf("%d requests in %v", n, took)
		}
	})
}

// TestNotifyAsTurnEnds: a script speaks at any moment, also as the turn
// takes its last look, reports, and as the next one starts, on real time.
// The model reads each word once, in order, and every request is one the API
// takes (modeltest).
func TestNotifyAsTurnEnds(t *testing.T) {
	const words = 20
	for range 50 {
		m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
			if n == 1 {
				return modeltest.Calls(script("a", fmt.Sprintf(`yield_control(); await new Promise(f => setTimeout(f, 1));
					for (let i = 0; i < %d; i++) { notify("w" + i); if (i %% 3) await new Promise(f => setTimeout(f)) }`, words)))
			}
			return modeltest.Answer("嗯。")
		})
		b := plainBench(t, m, "fake")
		for turn := 1; len(b.s.RunningScripts()) > 0 || turn < 3; turn++ {
			b.must(turn)
		}
		b.must(0) // for what came after the last one
		var got, want []string
		ps := m.Prompts()
		for _, it := range ps[len(ps)-1].Input {
			if _, text, ok := it.Notice(); ok {
				got = append(got, text)
			} else if it.IsToolOutput() { // said while exec still waited: with what it shows
				for _, w := range strings.Fields(it.Output) {
					if strings.HasPrefix(w, "w") && len(w) <= 3 {
						got = append(got, w)
					}
				}
			}
		}
		for i := range words {
			want = append(want, fmt.Sprintf("w%d", i))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("the model read %q", got)
		}
	}
}
