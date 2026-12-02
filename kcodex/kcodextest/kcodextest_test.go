package kcodextest_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Each test runs at both layers and checks one snapshot: the requests the
// model got are the same whichever fake stands in for it.

// A tool round: the model reads a file, then answers.
func TestToolRound(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Files: map[string]string{"a.txt": "42\n"}},
				modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"a.txt"}`)),
				modeltest.Answer("是 42。"))
			if res, err := h.Run("a.txt 里写的是几？"); err != nil || res.LastMessage != "是 42。" {
				t.Fatalf("Run = %+v, %v", res, err)
			}
			h.Snapshot("tool_round")
		})
	}
}

// Steered in while the reply is still coming: the commentary and the call
// that came in stay, the call is run and its output recorded, then the
// steered input; the next request carries all of it (instant interrupt).
func TestSteerSnapshot(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			g := modeltest.NewGate()
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Files: map[string]string{"a.txt": "42\n"}},
				modeltest.Items(modeltest.Message("commentary", "我先看看 a.txt。"),
					modeltest.Call("c1", "read_file", `{"path":"a.txt"}`)).Hold(3, g),
				modeltest.Answer("是 42，只说数字。"))
			turn := h.Start(context.Background(), "a.txt 里写的是几？")
			g.Wait(t)
			h.WaitFor("read_file done", func(ev kcodex.Event) bool { _, ok := ev.(kcodex.ToolDone); return ok })
			if err := h.Steer("只说数字"); err != nil {
				t.Fatal(err)
			}
			if _, err := turn.Wait(); err != nil {
				t.Fatal(err)
			}
			h.Snapshot("steer")
		})
	}
}

// Interrupted while the reply is still coming: the next turn's request
// carries the interrupted marker.
func TestInterruptSnapshot(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			g := modeltest.NewGate()
			h := kcodextest.New(t, l,
				modeltest.Items(modeltest.Message("commentary", "这个故事很长，")).Hold(2, g),
				modeltest.Answer("好，不讲了。"))
			ctx, cancel := context.WithCancel(context.Background())
			turn := h.Start(ctx, "讲个长故事")
			g.Wait(t)                                                // the reply got this far…
			h.WaitFor("the commentary", func(ev kcodex.Event) bool { // …and the turn has taken it in
				_, ok := ev.(kcodex.ItemReceived)
				return ok
			})
			cancel()
			if _, err := turn.Wait(); !errors.Is(err, kcodex.ErrInterrupted) {
				t.Fatalf("err = %v", err)
			}
			if _, err := h.Run("算了"); err != nil {
				t.Fatal(err)
			}
			h.Snapshot("interrupted")
		})
	}
}

// A test that fails gets the timeline and the requests in its log.
func TestFailureLog(t *testing.T) {
	f := &failing{TB: t, dir: t.TempDir()}
	h := kcodextest.New(f, kcodextest.Engine, modeltest.Answer("好。"))
	if _, err := h.Run("在吗"); err != nil {
		t.Fatal(err)
	}
	f.Errorf("the test went wrong")
	f.end()
	log := strings.Join(f.logs, "\n")
	for _, want := range []string{"what happened (engine layer)", `run "在吗"`, "request 1 sent: 1 items",
		"request 1: assistant/final_answer 好。", `→ "好。" after 1 requests`, "-- request 1 --", "00 user: 在吗"} {
		if !strings.Contains(log, want) {
			t.Errorf("no %q in the log:\n%s", want, log)
		}
	}
}

// failing stands in for *testing.T: it keeps the failures, the log and
// the cleanups, and makes its own temporary directory.
type failing struct {
	testing.TB
	dir      string
	failed   bool
	logs     []string
	cleanups []func()
}

func (f *failing) Helper()                        {}
func (f *failing) TempDir() string                { d, _ := os.MkdirTemp(f.dir, ""); return d }
func (f *failing) Failed() bool                   { return f.failed }
func (f *failing) Errorf(format string, a ...any) { f.failed = true }
func (f *failing) Logf(format string, a ...any)   { f.logs = append(f.logs, fmt.Sprintf(format, a...)) }
func (f *failing) Cleanup(fn func())              { f.cleanups = append(f.cleanups, fn) }
func (f *failing) end() {
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}
