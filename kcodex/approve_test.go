package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 110: the program that embeds kcodex is asked before a call runs.

func touch(id, name string) modeltest.Reply {
	return modeltest.Calls(modeltest.Call(id, "exec_command", `{"cmd":"touch `+name+`"}`))
}

// decided are the events that tell of approval and of running, a line each.
func decided(log *[]string) func(kcodex.Event) {
	return func(ev kcodex.Event) {
		switch ev := ev.(type) {
		case kcodex.ApprovalResolved:
			*log = append(*log, fmt.Sprintf("%s: %s by %s", ev.CallID, ev.Decision, ev.By))
		case kcodex.ToolStarted:
			*log = append(*log, ev.Call.CallID+" started")
		case kcodex.ToolDone:
			*log = append(*log, ev.Call.CallID+" done")
		case kcodex.ToolRefused:
			*log = append(*log, ev.Call.CallID+" refused")
		case kcodex.Warning:
			*log = append(*log, ev.Message)
		}
	}
}

// TestApprove, at each layer, with real commands: what the program says goes. It
// is told which call it is, and what will run, where.
func TestApprove(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			dir := t.TempDir()
			var asked []kcodex.ApprovalRequest
			answers := []kcodex.ApprovalAnswer{{Decision: kcodex.Approved}, {Decision: kcodex.Denied, Note: "叫 c.txt"}, {Decision: kcodex.ApprovedForSession}}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Cwd: dir, Tools: []kcodex.Tool{kcodex.ExecCommand()},
				Approve: func(_ context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
					asked = append(asked, r)
					return answers[len(asked)-1], nil
				}}},
				touch("c1", "a.txt"), touch("c2", "b.txt"), touch("c3", "c.txt"), touch("c4", "c.txt"), modeltest.Answer("好了。"))
			var log []string
			if _, err := h.Session.Run(t.Context(), "建两个文件", decided(&log)); err != nil {
				t.Fatal(err)
			}
			want := []string{"c1: approved by user", "c1 started", "c1 done", "c2: denied by user", "c2 refused",
				"c3: approved_for_session by user", "c3 started", "c3 done", "c4: approved by session", "c4 started", "c4 done"}
			if !slices.Equal(log, want) {
				t.Errorf("events %q\nwant   %q", log, want)
			}
			if len(asked) != 3 || asked[1].SessionID != h.Session.ID() || asked[1].TurnID != "1" || asked[1].CallID != "c2" ||
				asked[1].Kind != approval.Command || asked[1].Text != "touch b.txt" || asked[1].Dir != dir {
				t.Errorf("asked %+v", asked)
			}
			var made []string
			es, _ := os.ReadDir(dir)
			for _, e := range es {
				made = append(made, e.Name())
			}
			if !slices.Equal(made, []string{"a.txt", "c.txt"}) {
				t.Errorf("there are %v", made)
			}
			if out := output(h, "c2"); !strings.Contains(out, "did not run") || !strings.Contains(out, "叫 c.txt") {
				t.Errorf("the model reads %q", out)
			}
		})
	}
}

// output is what the model read as the result of a call, last.
func output(h *kcodextest.Harness, callID string) string {
	ps := h.Prompts()
	for _, it := range slices.Backward(ps[len(ps)-1].Input) {
		if it.IsToolOutput() && it.CallID == callID {
			return it.Output
		}
	}
	return ""
}

// TestApproveWho: who lets a command run, if anybody. Of the program's own tools
// it asks only if it can: they are there because it wants them called.
func TestApproveWho(t *testing.T) {
	yes := func(context.Context, kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
		return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
	}
	patch := modeltest.CustomCall("c3", "apply_patch", "*** Begin Patch\n*** Add File: p.txt\n+x\n*** End Patch\n")
	free := kcodex.ToolSpec{Type: "function", Name: "look", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
	own := free
	own.Name = "till"
	nothing := func(context.Context, struct{}) (string, error) { return "ok", nil }
	for _, tt := range []struct {
		name string
		with func(*kcodex.Config)
		want string // for exec_command, till, apply_patch, look
	}{
		{"nobody", func(*kcodex.Config) {}, "denied by nobody, ran, denied by nobody, ran"},
		{"somebody", func(c *kcodex.Config) { c.Approve = yes }, "approved by user, approved by user, approved by user, ran"},
		{"everything goes", func(c *kcodex.Config) { c.BypassApprovals = true }, "ran, ran, ran, ran"},
		{"everything goes, though somebody is there", func(c *kcodex.Config) { c.BypassApprovals, c.Approve = true, yes }, "ran, ran, ran, ran"},
		{"never", func(c *kcodex.Config) { c.Approval, c.Approve = kcodex.ApprovalNever, yes }, "denied by policy, ran, denied by policy, ran"},
		{"never, and nobody", func(c *kcodex.Config) { c.Approval = kcodex.ApprovalNever }, "denied by policy, ran, denied by policy, ran"},
		{"never, and everything goes", func(c *kcodex.Config) { c.Approval, c.BypassApprovals = kcodex.ApprovalNever, true }, "ran, ran, ran, ran"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := kcodex.Config{Cwd: t.TempDir(), ModelName: "gpt-6.2-sol", Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.ApplyPatch(),
				kcodex.NewTool(own, nothing), kcodex.FreeTool(kcodex.NewTool(free, nothing))}}
			tt.with(&cfg)
			h := kcodextest.NewWith(t, kcodextest.Options{Config: cfg}, touch("c1", "a.txt"), modeltest.Calls(modeltest.Call("c2", "till", `{}`)),
				modeltest.Calls(patch), modeltest.Calls(modeltest.Call("c4", "look", `{}`)), modeltest.Answer("好了。"))
			said, ran := map[string]string{}, map[string]bool{}
			if _, err := h.Session.Run(t.Context(), "做吧", func(ev kcodex.Event) {
				switch ev := ev.(type) {
				case kcodex.ApprovalResolved:
					said[ev.CallID] = fmt.Sprintf("%s by %s", ev.Decision, ev.By)
				case kcodex.ToolDone:
					ran[ev.Call.CallID] = true
				}
			}); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, id := range []string{"c1", "c2", "c3", "c4"} {
				switch {
				case said[id] == "" && ran[id]:
					got = append(got, "ran")
				case strings.HasPrefix(said[id], "denied") == ran[id]:
					t.Errorf("%s: %s, and ran: %v", id, said[id], ran[id])
				default:
					got = append(got, said[id])
				}
			}
			if s := strings.Join(got, ", "); s != tt.want {
				t.Errorf("%s\nwant %s", s, tt.want)
			}
			for i, name := range []string{"a.txt", "p.txt"} {
				if _, err := os.Stat(filepath.Join(cfg.Cwd, name)); (err == nil) != ran[[]string{"c1", "c3"}[i]] {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	}
}

// TestApproveFails: the program cannot ask after all, or says what is no answer.
// Nothing runs, the turn goes on, and whoever watches is told why.
func TestApproveFails(t *testing.T) {
	for _, tt := range []struct {
		name string
		a    kcodex.ApprovalAnswer
		err  error
		want string
	}{
		{"an error", kcodex.ApprovalAnswer{Decision: kcodex.Approved}, errors.New("the window is closed"), "Config.Approve: the window is closed: the call does not run"},
		{"nothing", kcodex.ApprovalAnswer{}, nil, `Config.Approve: session: that is no answer to whether a call may run: "": the call does not run`},
		{"for somebody else", kcodex.ApprovalAnswer{Decision: kcodex.Approved, By: approval.BySession}, nil,
			`Config.Approve: session: that is no answer to whether a call may run: "approved" by "session": the call does not run`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{Cwd: dir, Tools: []kcodex.Tool{kcodex.ExecCommand()},
				Approve: func(context.Context, kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) { return tt.a, tt.err }}},
				touch("c1", "a.txt"), modeltest.Answer("没建成。"))
			var log []string
			if _, err := h.Session.Run(t.Context(), "建个文件", decided(&log)); err != nil {
				t.Fatal(err)
			}
			if want := []string{tt.want, "c1: denied by nobody", "c1 refused"}; !slices.Equal(log, want) {
				t.Errorf("events %q\nwant   %q", log, want)
			}
			if es, _ := os.ReadDir(dir); len(es) > 0 {
				t.Errorf("there is %v", es)
			}
		})
	}
}

// cmdTool is a tool that has to be agreed to, on synctest's clock.
func cmdTool(ran *atomic.Int32) kcodex.Tool {
	return kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "till", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)},
		func(context.Context, struct{}) (string, error) { ran.Add(1); return "ok", nil })
}

// TestApproveTimeout: nobody comes. The turn goes on after a while, whatever
// Approve does then, and what it says too late runs nothing.
func TestApproveTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		var ran atomic.Int32
		h := kcodextest.NewWith(t, kcodextest.Options{Timeout: time.Hour, Config: kcodex.Config{ApprovalTimeout: 2 * time.Minute, Tools: []kcodex.Tool{cmdTool(&ran)},
			Approve: func(ctx context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
				if d, ok := ctx.Deadline(); !ok || d.Sub(began) != 2*time.Minute || r.Within != 2*time.Minute {
					t.Errorf("the deadline: %v, %v, %v; want 2m from now", d.Sub(began), ok, r.Within)
				}
				<-ctx.Done()
				if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
					t.Errorf("ctx: %v", ctx.Err())
				}
				time.Sleep(time.Second)
				return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
			}}},
			modeltest.Calls(modeltest.Call("c1", "till", `{}`)), modeltest.Answer("没人应。"))
		var log []string
		if _, err := h.Session.Run(t.Context(), "开钱箱", decided(&log)); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took != 2*time.Minute {
			t.Errorf("the turn took %v", took)
		}
		time.Sleep(time.Minute)
		if want := []string{"c1: denied by timeout", "c1 refused"}; !slices.Equal(log, want) || ran.Load() != 0 {
			t.Errorf("events %q\nwant   %q; ran %d times", log, want, ran.Load())
		}
		if out := output(h, "c1"); !strings.Contains(out, "2m") {
			t.Errorf("the model reads %q", out)
		}
	})
}

// TestApproveStopped: the user stops the turn while they are asked: by Run's ctx,
// or by what they answer. Approve's ctx ends, and what it returns runs nothing.
func TestApproveStopped(t *testing.T) {
	for _, answered := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered %v", answered), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var ran atomic.Int32
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				var told error
				h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{Tools: []kcodex.Tool{cmdTool(&ran)},
					Approve: func(ctx context.Context, _ kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
						if answered {
							return kcodex.ApprovalAnswer{Decision: kcodex.Abort}, nil
						}
						time.Sleep(time.Second)
						stop()
						<-ctx.Done()
						told = ctx.Err()
						return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
					}}},
					modeltest.Calls(modeltest.Call("c1", "till", `{}`), modeltest.Call("c2", "till", `{}`)))
				var log []string
				_, err := h.Session.Run(ctx, "开钱箱", decided(&log))
				if !errors.Is(err, kcodex.ErrInterrupted) || errors.Is(err, context.Canceled) == answered {
					t.Errorf("answered %v: %v", answered, err)
				}
				synctest.Wait()
				by := map[bool]string{false: "stop", true: "user"}[answered]
				if want := []string{"c1: abort by " + by, "c1 refused"}; ran.Load() != 0 || !slices.Equal(log, want) {
					t.Errorf("answered %v: events %q\nwant   %q; ran %d times", answered, log, want, ran.Load())
				}
				if !answered && !errors.Is(told, context.Canceled) {
					t.Errorf("Approve's ctx: %v", told)
				}
			})
		})
	}
}

// TestApproveLateScript: a script runs on when its turn is over, and its next call
// waits for a turn to run (Lesson 72). The Run of that turn has the program asked;
// the user may still be thinking when it returns, and what they say then holds.
// If the Run's ctx ends just as its turn does, the program can be asked no more,
// and the script reads so: it does not wait for ever.
func TestApproveLateScript(t *testing.T) {
	for _, cut := range []bool{false, true} {
		t.Run(fmt.Sprintf("cut %v", cut), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var ran atomic.Int32
				var asked []kcodex.ApprovalRequest
				first, second := modeltest.NewGate(), modeltest.NewGate() // each turn lasts long enough for the script to ask in it
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				b := newBench(t, kcodex.Config{Tools: []kcodex.Tool{cmdTool(&ran)},
					Approve: func(ctx context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
						asked = append(asked, r)
						if r.Tool == "work" {
							return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
						}
						select {
						case <-ctx.Done():
							return kcodex.ApprovalAnswer{}, ctx.Err()
						case <-time.After(time.Hour):
							return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
						}
					}}, nil,
					modeltest.Calls(script("a", `const w = tools.work({minutes: 5}); yield_control(); await w; await tools.till({})`)), modeltest.Answer("在跑了。").Hold(0, first),
					modeltest.Answer("嗯。").Hold(0, second))
				time.AfterFunc(time.Minute, first.Open)
				b.must(1)
				time.Sleep(time.Hour)
				time.AfterFunc(time.Minute, second.Open)
				var log []string
				if _, err := b.s.Run(ctx, "怎么样了", func(ev kcodex.Event) {
					decided(&log)(ev)
					if _, ok := ev.(kcodex.ReplyReceived); ok && cut {
						synctest.Wait()
						stop() // too late: the turn is over, though Run has yet to hear
						synctest.Wait()
					}
				}); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if len(asked) != 2 || asked[1].Script != "a" || asked[1].TurnID != "1" {
					t.Fatalf("asked %+v", asked)
				}
				time.Sleep(2 * time.Hour)
				if n := b.s.RunningScripts(); len(n) > 0 {
					t.Errorf("cut %v: it runs on: %v", cut, n)
				}
				if want := map[bool]int32{false: 1, true: 0}[cut]; ran.Load() != want {
					t.Errorf("cut %v: ran %d times, want %d", cut, ran.Load(), want)
				}
			})
		})
	}
}

// TestAllowedApprovals: the policies an administrator allows, for the first
// settings and for those that come later.
func TestAllowedApprovals(t *testing.T) {
	cfg := kcodex.Config{Model: modeltest.New(t), ModelName: "fake", AllowedApprovals: []string{kcodex.ApprovalNever}}
	if _, err := kcodex.New(cfg); err == nil || !strings.Contains(err.Error(), `Config.Approval: approval policy "on-request" is not allowed: never are`) {
		t.Errorf("the default: %v", err)
	}
	cfg.Approval = kcodex.ApprovalNever
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	policy := kcodex.ApprovalOnRequest
	if _, err := s.RunWith(t.Context(), "x", kcodex.SettingsUpdate{Approval: &policy}, nil); !errors.Is(err, kcodex.ErrSettings) {
		t.Errorf("a change: %v", err)
	}
	cfg.BypassApprovals = true
	if _, err := kcodex.New(cfg); err == nil || !strings.Contains(err.Error(), "BypassApprovals") {
		t.Errorf("everything goes: %v", err)
	}
	if _, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "fake", ApprovalTimeout: -1}); err == nil {
		t.Error("a timeout of less than nothing")
	}
}
