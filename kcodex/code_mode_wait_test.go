package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 72: a script that runs on when its call is over, and its turn.

// bench is a session, on synctest's clock, whose model writes scripts. Its
// tool work({minutes}) takes that long, and gives up a moment after it is
// told to.
type bench struct {
	t  *testing.T
	m  *modeltest.Model
	s  *kcodex.Session
	mu sync.Mutex
	// said is what each Run was told, a line each: the calls, with the
	// minute.
	said  []string
	start time.Time
}

func newBench(t *testing.T, cfg kcodex.Config, start func(*kcodex.Agent) (*kcodex.Session, error), replies ...modeltest.Reply) *bench {
	t.Helper()
	return newBenchOf(t, cfg, start, modeltest.New(t, replies...))
}

func newBenchOf(t *testing.T, cfg kcodex.Config, start func(*kcodex.Agent) (*kcodex.Session, error), m *modeltest.Model) *bench {
	t.Helper()
	b := &bench{t: t, m: m, start: time.Now()}
	work := kcodex.Parallel(kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "work", Parameters: json.RawMessage(`{"type":"object","properties":{"minutes":{"type":"number"}}}`)},
		func(ctx context.Context, a struct{ Minutes float64 }) (string, error) {
			select {
			case <-ctx.Done():
				time.Sleep(time.Millisecond)
				return "", ctx.Err()
			case <-time.After(time.Duration(a.Minutes * float64(time.Minute))):
				return "worked", nil
			}
		}))
	cfg.Model, cfg.ModelName = b.m, "fake"
	cfg.Tools = append(cfg.Tools, work, kcodex.CodeMode(), kcodex.CodeModeWait())
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if start == nil {
		start = func(a *kcodex.Agent) (*kcodex.Session, error) { return a.Start(t.Context()), nil }
	}
	if b.s, err = start(a); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.s.Close(); err != nil {
			t.Error(err)
		}
		time.Sleep(time.Second) // for work to give up
	})
	return b
}

// run runs a turn. n is its number, for said.
func (b *bench) run(n int, ctx context.Context) error {
	b.t.Helper()
	_, err := b.s.Run(ctx, fmt.Sprintf("第 %d 轮", n), func(ev kcodex.Event) {
		b.mu.Lock()
		defer b.mu.Unlock()
		line := ""
		switch ev := ev.(type) {
		case kcodex.ToolStarted:
			line = fmt.Sprintf("%s > %s started", ev.Parent, ev.Call.CallID)
		case kcodex.ToolDone:
			if line = fmt.Sprintf("%s > %s: ", ev.Parent, ev.Call.CallID) + strings.SplitN(ev.Output, "\n", 2)[0]; ev.Parent != "" {
				line = fmt.Sprintf("%s > %s: %s", ev.Parent, ev.Call.CallID, ev.Output)
			}
		default:
			return
		}
		b.said = append(b.said, fmt.Sprintf("%d run %d %s", int(time.Since(b.start).Minutes()), n, line))
	})
	return err
}

func (b *bench) must(n int) {
	b.t.Helper()
	if err := b.run(n, b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
}

// heard checks what the Runs were told, all but the calls of the model's.
func (b *bench) heard(want ...string) {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	got := slices.DeleteFunc(slices.Clone(b.said), func(s string) bool { return strings.Contains(s, "  > ") })
	if !slices.Equal(got, want) {
		b.t.Errorf("the Runs heard\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// read is what the model has read, in its last request, of call id.
func (b *bench) read(id string) string {
	ps := b.m.Prompts()
	for _, it := range ps[len(ps)-1].Input {
		if it.IsToolOutput() && it.CallID == id {
			return it.Output
		}
	}
	return ""
}

func (b *bench) reads(id string, want ...string) {
	b.t.Helper()
	got := b.read(id)
	for _, w := range want {
		if !strings.Contains(got, w) {
			b.t.Errorf("the model reads of %s\n%s\nwant %q in it", id, got, w)
		}
	}
}

// script is a call of exec.
func script(id, code string) codexapi.Item {
	b, _ := json.Marshal(map[string]string{"code": code})
	return modeltest.Call(id, "exec", string(b))
}

func waitCall(id, args string) codexapi.Item { return modeltest.Call(id, "wait", args) }

// begun is a script of three calls, that says so once it has begun.
const begun = `const w = tools.work({minutes: 5}); text("begun"); yield_control(); await w; text("one");
	await tools.work({minutes: 1}); text("two"); await tools.work({minutes: 1}); text("three")`

// TestScriptOutlivesTurn: a script runs on when its turn is over. Its call
// that runs then ends in time; the next one starts with the next turn, whose
// Run hears of it; the end is there for whoever asks.
func TestScriptOutlivesTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", begun)), modeltest.Answer("在跑了。"),
			modeltest.Calls(waitCall("b", `{"cell_id":"1","yield_time_ms":90000}`)), modeltest.Answer("快了。"),
			modeltest.Answer("嗯。"),
			modeltest.Calls(waitCall("c", `{"cell_id":"1","yield_time_ms":90000}`)), modeltest.Answer("好了。"))
		b.must(1)
		b.reads("a", "Script running with cell ID 1\n", "\nbegun\n", "Of those, not over yet: work")
		if ids := b.s.RunningScripts(); !slices.Equal(ids, []int{1}) {
			t.Errorf("running: %v", ids)
		}
		time.Sleep(time.Hour)
		b.must(2)
		b.reads("b", "Script running with cell ID 1\n", "\nOutput:\none\ntwo\n", "Calls it has made so far: work ×3")
		time.Sleep(time.Hour)
		b.must(3)
		if ids := b.s.RunningScripts(); len(ids) > 0 {
			t.Errorf("running: %v", ids)
		}
		b.must(4)
		b.reads("c", "Script completed\n", "\nOutput:\nthree")
		b.heard("0 run 1 a > a-1 started", "60 run 2 a > a-1: worked", "60 run 2 a > a-2 started",
			"61 run 2 a > a-2: worked", "61 run 2 a > a-3 started", "121 run 3 a > a-3: worked")
	})
}

// TestInterruptStopsScripts: the user stops a turn, and with it the scripts
// that earlier turns left running. The model hears that they do not run any
// more, and can ask how far they got.
func TestInterruptStopsScripts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", begun)), modeltest.Answer("在跑了。"),
			modeltest.Calls(script("b", strings.ReplaceAll(begun, "5", "50"))), modeltest.Answer("都在跑。"),
			modeltest.Calls(script("c", `text("c"); await tools.work({minutes: 30})`)), // stopped while it waits for this one
			modeltest.Calls(waitCall("d", `{"cell_id":"1"}`)), modeltest.Calls(waitCall("e", `{"cell_id":"3"}`)), modeltest.Answer("都停了。"),
			modeltest.Answer("没有在跑的。").Hold(0, g))
		b.must(1)
		b.must(2)
		stopped, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		if err := b.run(3, stopped); !errors.Is(err, kcodex.ErrInterrupted) {
			t.Fatal(err)
		}
		if ids := b.s.RunningScripts(); len(ids) > 0 {
			t.Errorf("running: %v", ids)
		}
		b.must(4)
		b.reads("c", "Script aborted by user\n", "\nOutput:\nc\n")
		b.reads("d", "Script aborted by user\n", "Calls it had made, which are not undone: work (1 failed)")
		b.reads("e", "error: script 3 is over, and you have been told all of it")
		const marker = "Scripts that were running were stopped as well: wait says how far each got (cell IDs: 1, 2). If any tools"
		if last := b.m.Prompts()[len(b.m.Prompts())-1].Input; !slices.ContainsFunc(last, func(it codexapi.Item) bool {
			return it.Role == "user" && strings.Contains(it.Content[0].Text, marker)
		}) {
			t.Errorf("no %q in the history", marker)
		}
		b.mu.Lock()
		said := strings.Join(b.said, "\n")
		b.mu.Unlock()
		for _, want := range []string{"run 3 a > a-1: aborted by user after", "run 3 b > b-1: aborted by user after", "run 3 c > c-1: aborted by user after"} {
			if !strings.Contains(said, want) {
				t.Errorf("the Runs heard\n%s\nwant %q", said, want)
			}
		}
		// Stopped again, with nothing left to stop: nothing is said of scripts.
		again, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := b.run(5, again); !errors.Is(err, kcodex.ErrInterrupted) {
			t.Fatal(err)
		}
	})
}

// TestCleanStopsScripts: what runs in the background is to stop: scripts
// too, between turns.
func TestCleanStopsScripts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, kcodex.Config{}, nil, modeltest.Calls(script("a", begun)), modeltest.Answer("在跑了。"),
			modeltest.Calls(waitCall("b", `{"cell_id":"1"}`)), modeltest.Answer("停了。"))
		b.must(1)
		if err := b.s.CleanBackgroundTerminals(t.Context()); err != nil {
			t.Fatal(err)
		}
		if ids := b.s.RunningScripts(); len(ids) > 0 {
			t.Errorf("running: %v", ids)
		}
		b.must(2)
		b.reads("b", "Script aborted by user\n")
	})
}

// TestCloseStopsScripts: a session closed while scripts run: they stop, and
// Close does not wait for what they wait for. That nothing of them is left
// running is synctest's to find.
func TestCloseStopsScripts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", begun)), modeltest.Calls(script("b", `yield_control(); setTimeout(() => {}, 1e9); await new Promise(() => {})`)), modeltest.Answer("在跑了。"))
		b.must(1)
		time.Sleep(10 * time.Minute) // a waits for the next turn to make its next call
		start := time.Now()
		if err := b.s.Close(); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 100*time.Millisecond {
			t.Errorf("Close took %v", took)
		}
	})
}

// TestSteerWhileScriptRuns: the user says something while the turn waits for
// a script. The model gets it at once, with what the script has shown by
// then; the script runs on.
func TestSteerWhileScriptRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBench(t, kcodex.Config{}, nil,
			modeltest.Calls(script("a", `// @exec: {"yield_time_ms": 300000}`+"\n"+`await tools.work({minutes: 0.5}); text("half"); await tools.work({minutes: 1}); text("all")`)),
			modeltest.Calls(waitCall("b", `{"cell_id":"1","yield_time_ms":300000}`)), modeltest.Answer("好了。"))
		time.AfterFunc(time.Minute, func() {
			if err := b.s.Steer(t.Context(), "先告诉我到哪了"); err != nil {
				t.Error(err)
			}
		})
		start := time.Now()
		b.must(1)
		if took := time.Since(start); took != 90*time.Second {
			t.Errorf("the turn took %v, want 90 s: the script was not held up", took)
		}
		b.reads("a", "Script running with cell ID 1\nWall time 60.0 seconds\nOutput:\nhalf\n")
		b.reads("b", "Script completed\nWall time 30.0 seconds\nOutput:\nall")
		ps := b.m.Prompts()
		if last := ps[1].Input[len(ps[1].Input)-1]; last.Role != "user" || last.Content[0].Text != "先告诉我到哪了" {
			t.Errorf("the second request ends in %+v", last)
		}
	})
}

// TestScriptsAfterResume: a session goes on from its file. The scripts it
// had do not run there, and the model, which may ask, is told so; the next
// one gets an ID the history does not have.
func TestScriptsAfterResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		b := newBench(t, kcodex.Config{SessionsDir: dir}, nil,
			modeltest.Calls(script("a", begun)), modeltest.Calls(script("b", begun)), modeltest.Answer("在跑了。"))
		b.must(1)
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
			modeltest.Calls(waitCall("c", `{"cell_id":"2"}`)), modeltest.Calls(script("d", begun)), modeltest.Answer("重跑了。"))
		b.must(2)
		b.reads("c", "error: script 2 is not to be had here: it was started before this session was resumed, or forked. What it did is done")
		b.reads("d", "Script running with cell ID 3\n")
	})
}

// TestScriptCallsHost: a script calls the host's tools when its turn is
// over: the next turn's Run has the program run them, and the answer finds
// the turn that asked. What the program does goes on when that Run is over,
// and its ctx, unless the ctx ended first: then the script is told.
func TestScriptCallsHost(t *testing.T) {
	const code = `const w = tools.work({minutes: 5}); yield_control(); await w;
		for (const id of ["O-1", "O-2", "O-3"]) try { text(await tools.till__refund({order_id: id})) } catch (e) { text(e.message) }`
	synctest.Test(t, func(t *testing.T) {
		var ran []string
		cfg := kcodex.Config{RunDynamicTool: func(ctx context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			ran = append(ran, c.TurnID+" "+c.CallID)
			select {
			case <-time.After(10 * time.Minute):
				return kcodex.ToolResult{Text: "refunded"}, nil
			case <-ctx.Done():
				return kcodex.ToolResult{}, ctx.Err()
			}
		}}
		b := newBench(t, cfg, func(a *kcodex.Agent) (*kcodex.Session, error) {
			return a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
		},
			modeltest.Calls(script("a", code)), modeltest.Answer("在跑了。"),
			modeltest.Calls(modeltest.Call("x", "work", `{"minutes":1}`)), modeltest.Answer("嗯。"),
			modeltest.Calls(modeltest.Call("y", "work", `{"minutes":1}`)), modeltest.Answer("嗯。"),
			modeltest.Calls(waitCall("z", `{"cell_id":"1","yield_time_ms":300000}`)), modeltest.Calls(waitCall("z2", `{"cell_id":"1","yield_time_ms":300000}`)), modeltest.Answer("退了。"))
		b.must(1)
		time.Sleep(time.Hour)
		ctx, cancel := context.WithCancel(t.Context())
		if err := b.run(2, ctx); err != nil { // O-1 begins
			t.Fatal(err)
		}
		cancel() // after Run: the program works on
		time.Sleep(time.Hour)
		b.must(3) // O-2 begins
		time.Sleep(time.Hour)
		b.must(4) // O-3 takes ten minutes
		b.reads("z2", "Script completed\n", "\nrefunded")
		if got := b.read("z") + b.read("z2"); strings.Count(got, "refunded") != 3 {
			t.Errorf("the model reads %s", got)
		}
		if want := []string{"1 a-2", "1 a-3", "1 a-4"}; !slices.Equal(ran, want) {
			t.Errorf("the program ran %q, want %q", ran, want)
		}
	})
}

// TestScriptCallsHostCut: Run's ctx ends when the turn is over already, but
// Run has not read so yet. The program is told to stop, and does; the
// interrupt stops nothing, for there is no turn. So the script runs on, and
// has to hear that its call will have no result.
func TestScriptCallsHostCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := kcodex.Config{RunDynamicTool: func(ctx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			<-ctx.Done()
			return kcodex.ToolResult{}, errors.New("the till is closed")
		}}
		b := newBench(t, cfg, func(a *kcodex.Agent) (*kcodex.Session, error) {
			return a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
		},
			modeltest.Calls(script("a", `const r = tools.till__refund({order_id: "O-1"}); await new Promise(done => setTimeout(done, 1000)); yield_control(); try { await r } catch (e) { text(e.message) }`)), modeltest.Answer("在跑了。"),
			modeltest.Calls(waitCall("b", `{"cell_id":"1"}`)), modeltest.Answer("没退成。"))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if _, err := b.s.Run(ctx, "退款", func(ev kcodex.Event) {
			if r, ok := ev.(kcodex.ReplyReceived); ok && !r.FollowUp {
				time.Sleep(time.Second) // the turn is over meanwhile
				cancel()
				time.Sleep(time.Second)
			}
		}); err != nil {
			t.Fatal(err)
		}
		if ctx.Err() == nil {
			t.Fatal("the ctx did not end while the turn did")
		}
		b.must(2)
		b.reads("b", "Script completed\n", "\ntill__refund: the till is closed")
	})
}

// TestWaitTurn: over each layer: a script hands back, the model asks again,
// and reads the rest.
func TestWaitTurn(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			open := make(chan struct{})
			hold := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "hold", Parameters: json.RawMessage(`{}`)},
				func(context.Context, struct{}) (string, error) { <-open; return "held", nil })
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Tools: []kcodex.Tool{hold, kcodex.CodeMode(), kcodex.CodeModeWait()}}},
				modeltest.Calls(script("a", `text("first"); const h = tools.hold({}); yield_control(); text(await h)`)),
				modeltest.Calls(waitCall("b", `{"cell_id":"1"}`)), modeltest.Answer("好了。"))
			turn := h.Start(t.Context(), "做")
			h.WaitFor("exec to hand back", func(ev kcodex.Event) bool {
				d, ok := ev.(kcodex.ToolDone)
				return ok && d.Call.CallID == "a"
			})
			close(open)
			if _, err := turn.Wait(); err != nil {
				t.Fatal(err)
			}
			if out := lastOutput(h); !strings.HasPrefix(out, "Script completed\n") || !strings.HasSuffix(out, "\nOutput:\nheld") {
				t.Errorf("the model reads %q", out)
			}
		})
	}
}
