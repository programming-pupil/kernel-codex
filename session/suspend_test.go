package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 40: Suspend.

// lockedRollout is newRollout with the sessions' writer locks in a
// folder of their own: the session holds its lock from its first line
// until its file is closed.
func lockedRollout(t *testing.T) (*rollout.Recorder, string) {
	t.Helper()
	dir, locks := t.TempDir(), t.TempDir()
	r, err := rollout.New(dir, rollout.SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000040",
		Originator: "kcodex_test", Source: "exec"}, rollout.Options{LockDir: locks})
	if err != nil {
		t.Fatal(err)
	}
	return r, locks
}

// suspended reads events up to the TurnSuspended of turn id, then the
// session's last one, ShutdownComplete; after it there are none.
func suspended(t *testing.T, s *Session, id string) {
	t.Helper()
	for {
		ev := next(t, s)
		switch ev.Msg.(type) {
		case TurnSuspended:
			if ev.ID != id {
				t.Fatalf("turn %s suspended, want %s", ev.ID, id)
			}
			if ev = next(t, s); !isShutdown(ev) {
				t.Fatalf("after TurnSuspended: %s, want ShutdownComplete", describe(ev))
			}
			if _, err := s.NextEvent(t.Context()); !errors.Is(err, ErrClosed) {
				t.Fatalf("after ShutdownComplete: %v, want ErrClosed", err)
			}
			return
		case TurnComplete, TurnAborted:
			if ev.ID == id {
				t.Fatalf("turn %s: %s, want TurnSuspended", id, describe(ev))
			}
		}
	}
}

func isShutdown(ev Event) bool {
	_, ok := ev.Msg.(ShutdownComplete)
	return ok
}

// TestSuspend: the model is thinking when the turn is suspended. The
// file reads as if the process had died then: the user's input is the
// last line, no turn_aborted after it, no marker, no task_complete. The
// session is over, its file closed: its writer lock is free the moment
// Suspend returns.
func TestSuspend(t *testing.T) {
	g := gate(modeltest.New(t)) // the gate never opens
	cfg := config(g)
	rec, locks := lockedRollout(t)
	cfg.Rollout = rec
	s := Start(t.Context(), cfg)
	if _, err := s.StartTurn(t.Context(), "把 go.mod 读一遍"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	out, err := s.Suspend(t.Context())
	if err != nil || out != (SuspendOutcome{TurnID: "1"}) {
		t.Fatalf("Suspend = %+v, %v; want turn 1 suspended", out, err)
	}
	l, err := rollout.Lock(locks, s.ID())
	if err != nil {
		t.Fatalf("the writer lock, right after Suspend: %v", err)
	}
	l.Release()
	suspended(t, s, "1")
	want := []string{
		"session_meta ",
		"response_item message developer 回答只用一句话。",
		"event_msg task_started 1",
		"turn_context gpt-6-luna",
		"response_item message user 把 go.mod 读一遍",
	}
	if got := describeLines(readRollout(t, rec.Path())); !slices.Equal(got, want) {
		t.Errorf("file:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, err := s.StartTurn(t.Context(), "还在吗"); !errors.Is(err, ErrClosed) {
		t.Errorf("StartTurn after Suspend: %v, want ErrClosed", err)
	}
}

// TestSuspendNothing: no turn is running, or the session writes no file:
// nothing is suspended, and the session goes on. Without a file, the
// turn running goes on too: it could go on from nowhere later.
func TestSuspendNothing(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好。"))
	g := gate(m)
	s := Start(t.Context(), config(g)) // no Rollout
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })
	if out, err := s.Suspend(t.Context()); err != nil || out != (SuspendOutcome{NotSuspended: NotActive}) {
		t.Fatalf("Suspend, idle = %+v, %v; want NotActive", out, err)
	}
	start, err := s.StartTurn(t.Context(), "你好")
	if err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if _, err := s.Suspend(t.Context()); !errors.Is(err, ErrNoRollout) {
		t.Fatalf("Suspend, no file: %v, want ErrNoRollout", err)
	}
	close(g.gate)
	if done := complete(t, s, start.TurnID); done.Err != nil || done.Result.LastMessage != "好。" {
		t.Errorf("the turn after Suspend failed: %+v", done)
	}
}

// TestSuspendDone: the turn has done its work, and only lets go of its
// room (Admit's release) when Suspend comes. It is over, not suspended:
// TurnComplete ends it as usual, and the session goes on. In the fake
// clock, Suspend waits past the 100ms a turn gets to stop.
func TestSuspendDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		releasing, letGo := make(chan struct{}), make(chan struct{})
		cfg := config(modeltest.New(t, modeltest.Answer("读完了。")))
		cfg.Admit = func(context.Context, string) (func(), error) {
			return func() { close(releasing); <-letGo }, nil
		}
		cfg.Rollout, _ = lockedRollout(t)
		s := Start(t.Context(), cfg)
		start, err := s.StartTurn(t.Context(), "把 go.mod 读一遍")
		if err != nil {
			t.Fatal(err)
		}
		<-releasing
		got := make(chan SuspendOutcome, 1)
		go func() {
			out, err := s.Suspend(t.Context())
			if err != nil {
				t.Error(err)
			}
			got <- out
		}()
		synctest.Wait()
		time.Sleep(time.Second) // past the grace
		close(letGo)
		if out := <-got; out != (SuspendOutcome{NotSuspended: NotActive}) {
			t.Fatalf("Suspend = %+v, want NotActive: the turn was done", out)
		}
		if done := complete(t, s, start.TurnID); done.Err != nil {
			t.Fatalf("the turn: %v", done.Err)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		lines := describeLines(readRollout(t, cfg.Rollout.Path()))
		if last := lines[len(lines)-1]; last != "event_msg task_complete 1" {
			t.Errorf("the file ends with %q, want task_complete 1", last)
		}
	})
}

// TestSuspendRecordsInput: the turn is suspended while it waits for its
// room, and its Admit does not listen: left behind after 100ms, the task
// never got to record the user's input. Suspend records it: the turn goes
// on from the file, and the file must say what the user asked.
func TestSuspendRecordsInput(t *testing.T) {
	entered, hold := make(chan struct{}), make(chan struct{})
	cfg := config(modeltest.New(t))
	cfg.Admit = func(ctx context.Context, _ string) (func(), error) {
		close(entered)
		<-hold // deaf to ctx
		return nil, ctx.Err()
	}
	cfg.Rollout, _ = lockedRollout(t)
	t.Cleanup(func() { close(hold) })
	s := Start(t.Context(), cfg)
	if _, err := s.StartTurn(t.Context(), "把 go.mod 读一遍"); err != nil {
		t.Fatal(err)
	}
	<-entered
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != "1" {
		t.Fatalf("Suspend = %+v, %v; want turn 1 suspended", out, err)
	}
	lines := describeLines(readRollout(t, cfg.Rollout.Path()))
	if last := lines[len(lines)-1]; last != "response_item message user 把 go.mod 读一遍" {
		t.Errorf("the file ends with %q, want the user's input:\n%s", last, strings.Join(lines, "\n"))
	}
}
