package session

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAdmitDenied: refused, the turn does not run. Its TurnComplete
// carries the refusal, the model is asked nothing, and the question is in
// the history all the same.
func TestAdmitDenied(t *testing.T) {
	noRoom := errors.New("no room")
	cfg := config(modeltest.New(t)) // no reply: asking the model fails the test
	cfg.Admit = func(context.Context, string) (func(), error) { return nil, noRoom }
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	start, err := s.StartTurn(t.Context(), "在吗？")
	if err != nil || start.TurnID != "1" {
		t.Fatalf("StartTurn = %+v, %v; want turn 1", start, err)
	}
	if got := describe(next(t, s)); got != "1 session.TurnStarted" {
		t.Fatalf("event 0 = %s, want TurnStarted", got)
	}
	ev := next(t, s)
	if done, ok := ev.Msg.(TurnComplete); !ok || !errors.Is(done.Err, noRoom) || done.Result.Requests != 0 {
		t.Fatalf("event 1 = %s %+v, want TurnComplete: no room, no request", describe(ev), ev.Msg)
	}
	if got := lastRecord(s); got != "在吗？" {
		t.Errorf("the history ends with %q, want the question", got)
	}
}

// TestAdmitWaitsInTurn: asking for room takes as long as it takes, and the
// loop does not wait: StartTurn is answered at once, TurnStarted is out,
// another StartTurn is answered NotIdle, and Shutdown stops the turn
// still asking. The question is in the history all the same.
func TestAdmitWaitsInTurn(t *testing.T) {
	asked := make(chan struct{})
	cfg := config(modeltest.New(t))
	cfg.Admit = func(ctx context.Context, _ string) (func(), error) {
		close(asked)
		<-ctx.Done() // no room, until the turn is stopped
		return nil, ctx.Err()
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	start := within(t, "StartTurn", func() TurnStart {
		r, err := s.StartTurn(t.Context(), "想想")
		if err != nil {
			t.Error(err)
		}
		return r
	})
	<-asked
	if got := describe(next(t, s)); got != start.TurnID+" session.TurnStarted" {
		t.Errorf("first event = %s, want TurnStarted", got)
	}
	again := within(t, "a second StartTurn", func() TurnStart {
		r, err := s.StartTurn(t.Context(), "再想想")
		if err != nil {
			t.Error(err)
		}
		return r
	})
	if again.NotStarted != NotIdle {
		t.Errorf("second StartTurn = %+v, want NotIdle", again)
	}
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, start.TurnID); !errors.Is(done.Err, context.Canceled) {
		t.Errorf("TurnComplete.Err = %v, want context.Canceled", done.Err)
	}
	if got := lastRecord(s); got != "想想" {
		t.Errorf("the history ends with %q, want the question", got)
	}
}

// TestAdmitRelease: every turn that got room, a command's included, gives
// it back once, before its TurnComplete is out, though giving it back
// takes a moment: by the time the client reads TurnComplete, the room is
// free for the next turn, in this session or another.
func TestAdmitRelease(t *testing.T) {
	var held, admitted, released atomic.Int32
	cfg := config(modeltest.New(t, modeltest.Answer("好。")))
	cfg.Admit = func(context.Context, string) (func(), error) {
		held.Add(1)
		admitted.Add(1)
		return func() {
			time.Sleep(20 * time.Millisecond) // telling a host far away
			held.Add(-1)
			released.Add(1)
		}, nil
	}
	s := Start(t.Context(), cfg)
	ask := func() string {
		start, err := s.StartTurn(t.Context(), "在吗？")
		if err != nil {
			t.Fatal(err)
		}
		return start.TurnID
	}
	for _, submit := range []func() string{ask, func() string { return shell(t, s, "true") }} {
		id := submit()
		complete(t, s, id)
		if held.Load() != 0 {
			t.Errorf("turn %s: room still held when TurnComplete is read", id)
		}
	}
	if a, r := admitted.Load(), released.Load(); a != 2 || r != 2 {
		t.Errorf("admitted %d, released %d; want 2 and 2", a, r)
	}
}
