package engine_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 32: a Model with another way to send, for when its own keeps
// failing, as a WebSocket has HTTP.

// twoWays fails over its own way with err, and answers over the other
// once FallBack was called.
type twoWays struct {
	own, other model.Model
	fellBack   atomic.Bool
	calls      atomic.Int32
}

func (m *twoWays) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if m.fellBack.Load() {
		return m.other.Stream(ctx, p)
	}
	return m.own.Stream(ctx, p)
}

func (m *twoWays) FallBack() bool {
	m.calls.Add(1)
	return m.fellBack.CompareAndSwap(false, true)
}

// The retries used up, the turn falls back: one FellBack, then the
// request again, the other way, its tries from zero.
func TestFallBackWhenRetriesUsedUp(t *testing.T) {
	dropped := errors.New("websocket closed by server before response.completed")
	var own []modeltest.Reply
	for range 6 { // the first try and five retries
		own = append(own, modeltest.Fail(dropped))
	}
	m := &twoWays{own: modeltest.New(t, own...), other: modeltest.New(t, modeltest.Answer("over HTTP"))}
	cfg, _ := newTurn(m)
	cfg.Retry = quick
	var fell []engine.FellBack
	retries := 0
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.FellBack:
			fell = append(fell, ev)
		case engine.Retrying:
			retries++
		}
	}
	res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "hi")
	if err != nil {
		t.Fatal(err)
	}
	if res.LastMessage != "over HTTP" || retries != 5 || len(fell) != 1 || fell[0].N != 6 || !errors.Is(fell[0].Err, dropped) {
		t.Fatalf("answer %q, %d retries, fell back %+v", res.LastMessage, retries, fell)
	}
}

// An error that no try gets past ends the turn: the other way would fail
// the same.
func TestNoFallBackWhenFatal(t *testing.T) {
	bad := modeltest.Fail(&codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Message: "bad"})
	m := &twoWays{own: modeltest.New(t, bad), other: modeltest.New(t)}
	cfg, _ := newTurn(m)
	cfg.Retry = quick
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "hi"); err == nil {
		t.Fatal("no error")
	}
	if m.calls.Load() != 0 {
		t.Fatal("fell back on a fatal error")
	}
}
