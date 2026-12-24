package kcodex_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 66: a session's DynamicTools are kept with it.

func ranIt(_ context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
	return kcodex.ToolResult{Text: "ran " + c.String()}, nil
}

// tillAgent is an Agent on m that keeps its sessions in st, and whose
// host's tools run runs.
func tillAgent(t *testing.T, m model.Model, st threadstore.Store, run runDynamic, ts ...kcodex.Tool) *kcodex.Agent {
	t.Helper()
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Store: st, RunDynamicTool: run,
		Tools: append([]kcodex.Tool{kcodex.UpdatePlan()}, ts...)})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// kept is a session with till's tools that ran a turn, closed, in st; its
// id.
func kept(t *testing.T, st threadstore.Store, ts ...kcodex.DynamicTool) string {
	t.Helper()
	if ts == nil {
		ts = []kcodex.DynamicTool{till()}
	}
	a := tillAgent(t, modeltest.New(t, tillCall("c1", "refund"), modeltest.Answer("退了。")), st, ranIt)
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: ts})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, "O-1 退款")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return s.ID()
}

// eachStore runs f on a store of files and on one in memory.
func eachStore(t *testing.T, f func(*testing.T, threadstore.Store)) {
	t.Run("files", func(t *testing.T) {
		st, err := threadstore.NewLocal(filepath.Join(t.TempDir(), "sessions"), threadstore.LocalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		f(t, st)
	})
	t.Run("memory", func(t *testing.T) { f(t, threadstore.NewMemory(nil)) })
}

// TestDynamicToolsKept: a session opened again, by its id, forked, or
// rolled back, has the tools its host gave it when it started, without
// the host saying them again, and the model can call them.
func TestDynamicToolsKept(t *testing.T) {
	want := []string{"update_plan", "till.refund", "till.list_refunds"}
	for how, open := range map[string]func(*kcodex.Agent, string) (*kcodex.Session, error){
		"resumed": func(a *kcodex.Agent, id string) (*kcodex.Session, error) { return a.ResumeID(t.Context(), id) },
		"forked": func(a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Fork(t.Context(), id, kcodex.ForkParams{})
		},
		"copied": func(a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Fork(t.Context(), id, kcodex.ForkParams{Copy: true})
		},
		"rolled back": func(a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1})
		},
	} {
		t.Run(how, func(t *testing.T) {
			eachStore(t, func(t *testing.T, st threadstore.Store) {
				id := kept(t, st)
				m := modeltest.New(t, tillCall("c2", "list_refunds"), modeltest.Answer("退过一笔。"), modeltest.Answer("在。"))
				a := tillAgent(t, m, st, ranIt)
				s, err := open(a, id)
				if err != nil {
					t.Fatal(err)
				}
				if got := s.DynamicTools(); !reflect.DeepEqual(got, []kcodex.DynamicTool{till()}) {
					t.Errorf("DynamicTools: %+v", got)
				}
				var w warnings
				if _, err := s.Run(t.Context(), "退过几笔", w.on); err != nil {
					t.Fatal(err)
				}
				ps := m.Prompts()
				if got := given(t, ps[0]); !slices.Equal(got, want) {
					t.Errorf("the model has %q, want %q", got, want)
				}
				input := ps[1].Input
				if out := input[len(input)-1].Output; out != "ran till.list_refunds" || len(w.all) != 0 {
					t.Errorf("the model reads %q; warnings %q", out, w.all)
				}
				// And again: what it was opened from is in its own file now.
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				again, err := a.ResumeID(t.Context(), s.ID())
				if err != nil {
					t.Fatal(err)
				}
				defer again.Close()
				run(t, again, "在吗")
				if got := given(t, m.Prompts()[2]); !slices.Equal(got, want) {
					t.Errorf("opened once more, the model has %q, want %q", got, want)
				}
			})
		})
	}
}

// TestDynamicToolsForkOpen: the session forked is open on the Agent, whose
// other settings the fork takes; its tools come along.
func TestDynamicToolsForkOpen(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	a := tillAgent(t, m, threadstore.NewMemory(nil), ranIt)
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run(t, s, "在吗")
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	run(t, f, "还在吗")
	if ps := m.Prompts(); !slices.Equal(given(t, ps[1]), given(t, ps[0])) {
		t.Errorf("the fork's model has %q, the other's %q", given(t, ps[1]), given(t, ps[0]))
	}
}

// TestDynamicToolsHostGone: opened again by a program that runs no such
// tools, the session goes on without them. The model is not given what
// would fail; whoever watches is told, once; and the file keeps them, for
// a program that does.
func TestDynamicToolsHostGone(t *testing.T) {
	eachStore(t, func(t *testing.T, st threadstore.Store) {
		id := kept(t, st)
		m := modeltest.New(t, tillCall("c2", "refund"), modeltest.Answer("退不了。"), modeltest.Answer("在。"))
		s, err := tillAgent(t, m, st, nil).ResumeID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		var w warnings
		for _, words := range []string{"O-2 也退", "在吗"} {
			if _, err := s.Run(t.Context(), words, w.on); err != nil {
				t.Fatal(err)
			}
		}
		if want := []string{"This session was started by a program with tools of its own, which nobody runs here. The model does not have them: till.refund, till.list_refunds."}; !slices.Equal(w.all, want) {
			t.Errorf("warnings %q\nwant %q", w.all, want)
		}
		ps := m.Prompts()
		if got := given(t, ps[0]); !slices.Equal(got, []string{"update_plan"}) {
			t.Errorf("the model has %q", got)
		}
		// The history has calls of theirs, and a model may well make one more.
		input := ps[1].Input
		if out := input[len(input)-1].Output; !strings.Contains(out, "till.refund") || !strings.HasPrefix(out, "error: ") {
			t.Errorf("it calls one all the same, and reads %q", out)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		m = modeltest.New(t, modeltest.Answer("回来了。"))
		s, err = tillAgent(t, m, st, ranIt).ResumeID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		run(t, s, "在吗")
		if got := given(t, m.Prompts()[0]); len(got) != 3 {
			t.Errorf("the host back, the model has %q", got)
		}
	})
}

// TestDynamicToolsTakenSince: the program has a tool of that name of its
// own now. A new session would be refused; this one goes on, with the
// others, and says which it lost.
func TestDynamicToolsTakenSince(t *testing.T) {
	st := threadstore.NewMemory(nil)
	id := kept(t, st, till(), kcodex.DynamicFunction("list_dir", "", orderSchema), kcodex.DynamicFunction("print", "", orderSchema))
	m := modeltest.New(t, modeltest.Answer("在。"))
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s, err := tillAgent(t, m, st, ranIt, kcodex.ListDir(root)).ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var w warnings
	if _, err := s.Run(t.Context(), "在吗", w.on); err != nil {
		t.Fatal(err)
	}
	if want := []string{"update_plan", "list_dir", "till.refund", "till.list_refunds", "print"}; !slices.Equal(given(t, m.Prompts()[0]), want) {
		t.Errorf("the model has %q, want %q", given(t, m.Prompts()[0]), want)
	}
	if want := []string{"Tools this session was started with cannot be used here, and are left out:\ndynamic tool list_dir: the name is taken by a tool that is here already"}; !slices.Equal(w.all, want) {
		t.Errorf("warnings %q\nwant %q", w.all, want)
	}
}

// TestDynamicToolsManyGone: the warning names the first few.
func TestDynamicToolsManyGone(t *testing.T) {
	st := threadstore.NewMemory(nil)
	ts := []kcodex.DynamicTool{till()}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		ts = append(ts, kcodex.DynamicFunction(n, "", orderSchema))
	}
	id := kept(t, st, ts...)
	s, err := tillAgent(t, modeltest.New(t, modeltest.Answer("在。")), st, nil).ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var w warnings
	if _, err := s.Run(t.Context(), "在吗", w.on); err != nil || len(w.all) != 1 || !strings.HasSuffix(w.all[0], "till.refund, till.list_refunds, a, b, c, d, e, f and 2 more.") {
		t.Errorf("%v, warnings %q", err, w.all)
	}
}

// TestDynamicToolsInFile: the first line of the file has the tools, as
// Codex writes them, and that of a session with none says nothing of them.
func TestDynamicToolsInFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	a, err := kcodex.New(kcodex.Config{Model: modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。")), ModelName: "fake",
		SessionsDir: dir, RunDynamicTool: ranIt, SessionMeta: kcodex.SessionMeta{DynamicTools: &[]dynamic.Tool{till()}}})
	if err != nil {
		t.Fatal(err)
	}
	with, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{kcodex.DynamicFunction("count", "Counts.", orderSchema)}})
	if err != nil {
		t.Fatal(err)
	}
	without := a.Start(t.Context())
	for s, want := range map[*kcodex.Session]string{
		with:    `"dynamic_tools":[{"type":"function","name":"count","description":"Counts.","inputSchema":` + orderSchema + `}]`,
		without: "",
	} {
		run(t, s, "在吗")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(s.RolloutPath())
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(string(b), "\n")
		if want == "" && strings.Contains(first, "dynamic_tools") || !strings.Contains(first, want) {
			t.Errorf("the first line: %s\nwant %q in it", first, want)
		}
		if meta, err := rollout.ReadMeta(s.RolloutPath()); err != nil || (meta.DynamicTools != nil) != (want != "") {
			t.Errorf("read back: %+v, %v", meta, err)
		}
	}
}

// TestDynamicToolsRecover: the process ended while the host was at it, and
// the turn goes on in another: the model is told that the refund may have
// been paid, and has the tool to look with.
func TestDynamicToolsRecover(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	at := func(m model.Model, run runDynamic) *kcodex.Agent {
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", SessionsDir: dir, RunDynamicTool: run})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	called, told := make(chan struct{}), make(chan struct{})
	s, err := at(modeltest.New(t, tillCall("c1", "refund")), func(ctx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		close(called)
		<-ctx.Done()
		close(told)
		return kcodex.ToolResult{}, ctx.Err()
	}).StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { _, err := s.Run(t.Context(), "O-1 退款", nil); ended <- err }()
	<-called
	turn, err := s.Suspend(t.Context())
	if err != nil || turn == "" {
		t.Fatalf("Suspend = %q, %v", turn, err)
	}
	if err := <-ended; !errors.Is(err, kcodex.ErrSuspended) {
		t.Errorf("Run: %v, want ErrSuspended", err)
	}
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Error("the turn is over, and the ctx of RunDynamicTool is not")
	}
	m := modeltest.New(t, tillCall("c2", "list_refunds"), modeltest.Answer("没退过，再退。"))
	again, err := at(m, ranIt).ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if _, err := again.Recover(t.Context(), turn, nil); err != nil {
		t.Fatal(err)
	}
	ps := m.Prompts()
	first, second := ps[0].Input, ps[1].Input
	if out := first[len(first)-1].Output; !strings.HasSuffix(out, mayBeDone) {
		t.Errorf("the model reads %q", out)
	}
	if out := second[len(second)-1].Output; out != "ran till.list_refunds" {
		t.Errorf("then it reads %q", out)
	}
}
