package engine_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 110: somebody has to agree to a call before it runs. Here a table
// does: what is said of each call, and after how many minutes. free is a tool
// nobody need be asked about, look runs beside other calls, note alone, batch
// makes calls, each takes as many minutes as its arguments say.

type verdict struct {
	after int // minutes
	ok    bool
	late  bool   // says yes as the turn is stopped, instead of giving up
	stop  func() // no, and this stops the turn
}

type asking struct {
	mu   sync.Mutex
	log  []string
	ran  map[string]bool
	reqs map[string]approval.Request
	out  map[string]string
	h    []codexapi.Item
}

// askTurn runs a turn whose model makes calls, then answers.
func askTurn(t *testing.T, ctx context.Context, say func(id string) verdict, batch func(ctx context.Context) string, calls ...codexapi.Item) (*asking, error) {
	t.Helper()
	a := &asking{ran: map[string]bool{}, reqs: map[string]approval.Request{}, out: map[string]string{}}
	start := time.Now()
	at := func(format string, args ...any) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.log = append(a.log, fmt.Sprintf("%d ", int(time.Since(start).Minutes()))+fmt.Sprintf(format, args...))
	}
	cfg, _ := newTurn(modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		if n == 1 {
			return modeltest.Calls(calls...)
		}
		return modeltest.Answer("好了。")
	}))
	cfg.Parallel = func(tool string) bool { return tool == "look" || tool == "free" }
	cfg.FinishesOnCancel = func(tool string) bool { return tool == "batch" }
	cfg.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
		a.mu.Lock()
		a.ran[call.CallID] = true
		a.mu.Unlock()
		if call.Name == "batch" {
			return codexapi.Result{Text: batch(ctx)}, true
		}
		var minutes int
		_, _ = fmt.Sscan(call.Arguments, &minutes)
		select {
		case <-time.After(time.Duration(minutes) * time.Minute):
			return codexapi.Result{Text: call.Name + " done"}, true
		case <-ctx.Done():
			return codexapi.Result{Text: ctx.Err().Error()}, false
		}
	}
	cfg.Approval = func(_ context.Context, call codexapi.Item) approval.Request {
		r := approval.Request{Tool: call.Name, Text: call.Arguments, Need: approval.Must}
		if call.Name == "free" || call.Name == "batch" {
			r.Need = approval.Free
		}
		return r
	}
	cfg.Approve = func(_ context.Context, call codexapi.Item, r approval.Request) func(context.Context) (bool, string) {
		if r.Need == approval.Free {
			t.Errorf("%s: asked about, and free", call.CallID)
		}
		return func(ctx context.Context) (bool, string) {
			at("ask %s", call.CallID)
			a.mu.Lock()
			a.reqs[call.CallID] = r
			a.mu.Unlock()
			s := say(call.CallID)
			select {
			case <-time.After(time.Duration(s.after) * time.Minute):
				if s.stop != nil {
					s.stop()
					<-ctx.Done()
				}
				return s.ok, "no to " + call.CallID
			case <-ctx.Done():
				return s.late, "nobody said yes to " + call.CallID
			}
		}
	}
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.ToolStarted:
			at("start %s", ev.Call.CallID)
		case engine.ToolDone:
			at("done %s: %s", ev.Call.CallID, ev.Output)
		case engine.ToolRefused:
			at("refused %s: %s%s", ev.Call.CallID, ev.Output, map[bool]string{true: " (stopped)"}[ev.Stopped])
		}
	}
	h := newHistory()
	_, err := engine.RunTurn(ctx, cfg, h, "做吧")
	a.h = h.ForPrompt()
	for _, it := range a.h {
		if it.IsToolOutput() {
			if _, twice := a.out[it.CallID]; twice {
				t.Errorf("%s has two results", it.CallID)
			}
			a.out[it.CallID] = it.Output
		}
	}
	return a, err
}

// A call not agreed to does not run; the model reads what whoever asked says
// of it, and the call after it is asked about only then.
func TestRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, err := askTurn(t, t.Context(), func(id string) verdict { return verdict{after: 2, ok: id == "c2"} }, nil,
			modeltest.Call("c1", "note", "5"), modeltest.Call("c2", "note", "1"))
		if err != nil {
			t.Fatal(err)
		}
		same(t, a.log, "0 ask c1", "2 refused c1: no to c1", "2 ask c2", "4 start c2", "5 done c2: note done")
		if a.ran["c1"] || !a.ran["c2"] {
			t.Errorf("ran: %v", a.ran)
		}
		if a.out["c1"] != "no to c1" || a.out["c2"] != "note done" {
			t.Errorf("the model reads %v", a.out)
		}
	})
}

// A call waits with its place taken: the one after it may work on what it
// changes, and is asked about when it is done. Those that may run beside it are
// asked about with it, and what is free starts at once.
func TestAskedInPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, err := askTurn(t, t.Context(), func(id string) verdict { return verdict{after: 1, ok: true} }, nil,
			modeltest.Call("c1", "note", "3"), modeltest.Call("c2", "look", "1"), modeltest.Call("c3", "free", "1"), modeltest.Call("c4", "look", "2"))
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(a.log, "4 done c1: note done")
		if i < 0 || !slices.Equal(a.log[:i], []string{"0 ask c1", "1 start c1"}) {
			t.Fatalf("until c1 is done:\n%s", strings.Join(a.log, "\n"))
		}
		rest := slices.Clone(a.log[i+1:])
		slices.Sort(rest)
		same(t, rest, "4 ask c2", "4 ask c4", "4 start c3", "5 done c3: free done", "5 start c2", "5 start c4", "6 done c2: look done", "7 done c4: look done")
	})
}

// The turn is stopped while the user thinks. The call has not run, and nothing
// says that it was aborted after so many seconds; that somebody agrees at that
// very moment changes nothing any more.
func TestStoppedWhileAsked(t *testing.T) {
	for _, late := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			a, err := askTurn(t, ctx, func(string) verdict { return verdict{after: 60, late: late} }, nil,
				modeltest.Call("c1", "note", "5"), modeltest.Call("c2", "note", "1"))
			if err == nil {
				t.Fatal("not stopped")
			}
			what := "nobody said yes to c1"
			if late {
				what = "aborted before dispatch"
			}
			same(t, a.log, "0 ask c1", "3 refused c1: "+what+" (stopped)")
			if len(a.ran) > 0 || a.out["c1"] != what || a.out["c2"] != "aborted before dispatch" {
				t.Errorf("late %v: ran %v, the model reads %v", late, a.ran, a.out)
			}
		})
	}
}

// Whoever is asked says no and stops the turn, and the answer comes as the turn
// ends, one before the other: the call behind it is not asked about either way.
func TestRefusedAndStopped(t *testing.T) {
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a, err := askTurn(t, ctx, func(string) verdict { return verdict{after: 1, stop: cancel} }, nil,
				modeltest.Call("c1", "note", "5"), modeltest.Call("c2", "note", "1"))
			if err == nil {
				t.Fatal("not stopped")
			}
			same(t, a.log, "0 ask c1", "1 refused c1: no to c1 (stopped)")
			if len(a.ran) > 0 || a.out["c1"] != "no to c1" || a.out["c2"] != "aborted before dispatch" {
				t.Errorf("ran %v, the model reads %v", a.ran, a.out)
			}
		})
	}
}

// Somebody says yes, and the turn is stopped, while the turn itself is busy with something
// else: it finds both at once, and the call does not run, whichever it takes up.
func TestStoppedWithAYes(t *testing.T) {
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			cfg, ran := newTurn(modeltest.New(t, modeltest.Calls(open("c1", "红盒子"), open("c2", "蓝盒子"))))
			cfg.Parallel = func(string) bool { return true }
			cfg.Approval = func(_ context.Context, c codexapi.Item) approval.Request {
				return approval.Request{Need: approval.Must, Tool: c.Name, Text: c.Arguments}
			}
			cfg.Approve = func(_ context.Context, c codexapi.Item, _ approval.Request) func(context.Context) (bool, string) {
				return func(context.Context) (bool, string) {
					if c.CallID == "c2" {
						time.Sleep(2 * time.Minute)
					}
					return true, ""
				}
			}
			var c2 []string
			cfg.Notify = func(ev engine.Event) {
				switch ev := ev.(type) {
				case engine.ToolDone: // of c1: whoever listens takes their time, from before the yes until after the stop
					time.Sleep(4 * time.Minute)
				case engine.ToolStarted:
					c2 = append(c2, "start "+ev.Call.CallID)
				case engine.ToolRefused:
					c2 = append(c2, fmt.Sprintf("refused %s: %s %v", ev.Call.CallID, ev.Output, ev.Stopped))
				}
			}
			if _, err := engine.RunTurn(ctx, cfg, newHistory(), "打开"); err == nil {
				t.Fatal("not stopped")
			}
			if want := []string{"start c1", "refused c2: aborted before dispatch true"}; !slices.Equal(c2, want) || len(*ran) != 1 {
				t.Errorf("%q, want %q; ran %d", c2, want, len(*ran))
			}
		})
	}
}

// How long the user thought is no part of how long the call ran.
func TestAbortedAfterAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
		defer cancel()
		a, err := askTurn(t, ctx, func(string) verdict { return verdict{after: 9, ok: true} }, nil, modeltest.Call("c1", "note", "5"))
		if err == nil {
			t.Fatal("not stopped")
		}
		same(t, a.log, "0 ask c1", "9 start c1", "10 done c1: aborted by user after 60.0s")
	})
}

// A script's calls are asked about one by one, and say whose they are; the
// script hears no for an answer.
func TestNestedAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, err := askTurn(t, t.Context(), func(id string) verdict { return verdict{after: 1, ok: id != "s-2"} }, func(ctx context.Context) string {
			var out []string
			for range 3 {
				r, ok := ask(ctx, "note", 1)()
				out = append(out, fmt.Sprint(r.Text, " ", ok))
			}
			return strings.Join(out, ", ")
		}, modeltest.Call("s", "batch", "{}"))
		if err != nil {
			t.Fatal(err)
		}
		same(t, a.log, "0 start s", "0 ask s-1", "1 start s-1", "2 done s-1: note done",
			"2 ask s-2", "3 refused s-2: no to s-2", "3 ask s-3", "4 start s-3", "5 done s-3: note done",
			"5 done s: note done true, no to s-2 false, note done true")
		if r := a.reqs["s-2"]; r.Script != "s" || r.Text != "1" {
			t.Errorf("asked with %+v", r)
		}
	})
}

func TestNestedStoppedWhileAsked(t *testing.T) {
	for _, late := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			a, err := askTurn(t, ctx, func(string) verdict { return verdict{after: 60, late: late} }, func(ctx context.Context) string {
				r, ok := ask(ctx, "note", 1)()
				return fmt.Sprint(r.Text, " ", ok)
			}, modeltest.Call("s", "batch", "{}"))
			if err == nil {
				t.Fatal("not stopped")
			}
			what := "nobody said yes to s-1"
			if late {
				what = "aborted before dispatch"
			}
			same(t, a.log, "0 start s", "0 ask s-1", "3 refused s-1: "+what+" (stopped)", "3 done s: "+what+" false")
			if a.ran["s-1"] {
				t.Error("it ran")
			}
		})
	}
}

// Without anything that says what a call is, each is asked about, by its name
// and what it was given; one that was cut off is not: it does not run anyway.
func TestAskedByDefault(t *testing.T) {
	half := modeltest.Call("c2", "note", `{"a`)
	half.Status = "incomplete"
	cfg, ran := newTurn(modeltest.New(t, modeltest.Calls(open("c1", "红盒子")), modeltest.Answer("好了。")))
	var got []approval.Request
	cfg.Approve = func(_ context.Context, _ codexapi.Item, r approval.Request) func(context.Context) (bool, string) {
		got = append(got, r)
		return func(context.Context) (bool, string) { return false, "no" }
	}
	if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "打开"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Need != approval.Ask || got[0].Tool != "open_box" || !strings.Contains(got[0].Text, "红盒子") || len(*ran) != 0 {
		t.Errorf("asked %+v, ran %v", got, *ran)
	}
}

// Whatever is said, whenever the turn is stopped: what was not agreed to never
// ran, what ran was started after it was agreed to, and each call has one
// result.
func TestAskedAnyway(t *testing.T) {
	seed := rand.Uint64()
	rnd := rand.New(rand.NewPCG(seed, 3))
	refusedOnes, stoppedOnes := 0, 0
	for i := range 300 {
		synctest.Test(t, func(t *testing.T) {
			answers := map[string]verdict{}
			var calls []codexapi.Item
			n := 1 + rnd.IntN(5)
			for k := range n {
				id := fmt.Sprintf("c%d", k+1)
				name := []string{"note", "look", "free", "batch"}[rnd.IntN(4)]
				calls = append(calls, modeltest.Call(id, name, fmt.Sprint(rnd.IntN(4))))
				for j := range 4 {
					sub := id
					if j > 0 {
						sub = fmt.Sprintf("%s-%d", id, j)
					}
					answers[sub] = verdict{after: rnd.IntN(4), ok: rnd.IntN(3) > 0, late: rnd.IntN(2) == 0}
				}
			}
			names := []string{[]string{"note", "look", "free"}[rnd.IntN(3)], []string{"note", "look", "free"}[rnd.IntN(3)], "look"}
			ctx := t.Context()
			if rnd.IntN(2) == 0 {
				c, cancel := context.WithTimeout(ctx, time.Duration(rnd.IntN(8))*time.Minute+time.Second)
				defer cancel()
				ctx = c
			}
			a, err := askTurn(t, ctx, func(id string) verdict { return answers[id] }, func(ctx context.Context) string {
				var waits []func() (codexapi.Result, bool)
				for _, name := range names {
					waits = append(waits, ask(ctx, name, 1))
				}
				for _, w := range waits {
					w()
				}
				return "batch done"
			}, calls...)
			synctest.Wait()
			if err != nil {
				stoppedOnes++
				if _, timed := ctx.Deadline(); !timed {
					t.Fatalf("seed %d, turn %d: %v", seed, i, err)
				}
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			whole := strings.Join(a.log, "\n")
			started, refused := map[string]bool{}, map[string]bool{}
			for _, l := range a.log {
				f := strings.Fields(l)
				id := strings.TrimSuffix(f[2], ":")
				switch f[1] {
				case "start":
					started[id] = true
				case "refused":
					refused[id] = true
					refusedOnes++
				}
			}
			for id := range a.ran {
				if _, asked := a.reqs[id]; asked && !answers[id].ok || !started[id] || refused[id] {
					t.Fatalf("seed %d, turn %d: %s ran (started %v, refused %v)\n%s", seed, i, id, started[id], refused[id], whole)
				}
			}
			for id := range refused {
				if started[id] {
					t.Fatalf("seed %d, turn %d: %s was refused, and started\n%s", seed, i, id, whole)
				}
			}
			for _, c := range calls {
				if a.out[c.CallID] == "" && strings.Contains(whole, c.CallID) {
					t.Fatalf("seed %d, turn %d: %s has no result\n%s", seed, i, c.CallID, whole)
				}
			}
		})
	}
	if refusedOnes < 100 || stoppedOnes < 30 {
		t.Errorf("seed %d: the walk met %d refused calls and %d stopped turns: too few to say much", seed, refusedOnes, stoppedOnes)
	}
}

// The user agrees to one thing, and by then it is another: it is asked about
// anew, and what runs is what was agreed to last.
func TestAskedAnew(t *testing.T) {
	for _, tt := range []struct {
		name    string
		change  func(n int, r *approval.Request)
		want    int // how often it is asked about
		changed []string
	}{
		{"the same", func(int, *approval.Request) {}, 1, nil},
		{"a file it runs", func(n int, r *approval.Request) {
			r.Runs = []approval.File{{Path: "/w/fix.sh", Sum: fmt.Sprint(min(n, 2))}}
		}, 2, []string{"/w/fix.sh"}},
		{"it is there no more", func(n int, r *approval.Request) {
			if n == 1 {
				r.Runs = []approval.File{{Path: "/w/fix.sh", Sum: "1"}}
			}
		}, 2, []string{"/w/fix.sh"}},
		{"where it writes", func(n int, r *approval.Request) { r.Paths = []string{fmt.Sprint(min(n, 3))} }, 3, nil},
		{"nothing to ask any more", func(n int, r *approval.Request) {
			if n > 1 {
				r.Need = approval.Free
			}
		}, 1, nil},
		{"other words about it", func(n int, r *approval.Request) { r.Reason = fmt.Sprint(n) }, 1, nil},
	} {
		cfg, ran := newTurn(modeltest.New(t, modeltest.Calls(open("c1", "红盒子")), modeltest.Answer("好了。")))
		looks := 0
		cfg.Approval = func(_ context.Context, c codexapi.Item) approval.Request {
			looks++
			r := approval.Request{Need: approval.Must, Tool: c.Name, Text: c.Arguments}
			tt.change(looks, &r)
			return r
		}
		var asked []approval.Request
		cfg.Approve = func(_ context.Context, _ codexapi.Item, r approval.Request) func(context.Context) (bool, string) {
			return func(context.Context) (bool, string) {
				asked = append(asked, r)
				return true, ""
			}
		}
		if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "打开"); err != nil {
			t.Fatal(err)
		}
		if len(asked) != tt.want || len(*ran) != 1 {
			t.Errorf("%s: asked %d times, want %d; ran %d", tt.name, len(asked), tt.want, len(*ran))
			continue
		}
		if tt.want > 1 && !slices.Equal(asked[len(asked)-1].Changed, tt.changed) {
			t.Errorf("%s: changed: %v, want %v", tt.name, asked[len(asked)-1].Changed, tt.changed)
		}
	}
}
