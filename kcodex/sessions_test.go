package kcodex

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Several sessions on one Agent.

// turnstile holds each request until the test lets one through, or the
// request ends. arrived says when each comes in.
type turnstile struct {
	*modeltest.Model
	arrived chan struct{}
	pass    chan struct{} // a value lets one request through
}

func newTurnstile(m *modeltest.Model) *turnstile {
	return &turnstile{Model: m, arrived: make(chan struct{}, 10), pass: make(chan struct{}, 10)}
}

func (ts *turnstile) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	ts.arrived <- struct{}{}
	select {
	case <-ts.pass:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return ts.Model.Stream(ctx, p)
}

// quiet fails the test if c gives a value within 50ms.
func quiet[T any](t *testing.T, what string, c <-chan T) {
	t.Helper()
	select {
	case <-c:
		t.Fatal(what)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestMaxTurns: three sessions, room for two turns. The third turn's
// request waits until one of the first two is over.
func TestMaxTurns(t *testing.T) {
	m := newTurnstile(modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。")))
	a, err := New(Config{Model: m, ModelName: "gpt-6-luna", MaxTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	var runs []<-chan ran
	for i := range 3 {
		runs = append(runs, runAsync(t.Context(), start(t, a), fmt.Sprint("问题", i)))
	}
	waitFor(t, "a request", m.arrived)
	waitFor(t, "a second request", m.arrived)
	quiet(t, "a third turn sent its request while two ran", m.arrived)
	m.pass <- struct{}{} // one of the two ends, and gives its room back
	waitFor(t, "the third request", m.arrived)
	m.pass <- struct{}{}
	m.pass <- struct{}{}
	for i, c := range runs {
		if r := waitFor(t, "end of Run", c); r.err != nil {
			t.Errorf("session %d: %v", i, r.err)
		}
	}
}

// TestMaxTurnsInterrupt: a turn waiting for room can be stopped while it
// waits; the turn that has the room goes on.
func TestMaxTurnsInterrupt(t *testing.T) {
	m := newTurnstile(modeltest.New(t, modeltest.Answer("一。")))
	a, err := New(Config{Model: m, ModelName: "gpt-6-luna", MaxTurns: 1})
	if err != nil {
		t.Fatal(err)
	}
	first := runAsync(t.Context(), start(t, a), "问题一")
	waitFor(t, "first request", m.arrived)
	ctx, cancel := context.WithCancel(t.Context())
	second := runAsync(ctx, start(t, a), "问题二")
	quiet(t, "the second turn sent its request", m.arrived)
	cancel()
	if r := waitFor(t, "end of the second Run", second); !errors.Is(r.err, ErrInterrupted) {
		t.Fatalf("second Run: %v, want ErrInterrupted", r.err)
	}
	m.pass <- struct{}{}
	if r := waitFor(t, "end of the first Run", first); r.err != nil {
		t.Fatalf("first Run: %v", r.err)
	}
}

// TestToolsShared: the sessions of an Agent share its tools, and two of
// them may run the same tool at once, though it is not Parallel: the gate
// that runs such a call alone holds within one request.
func TestToolsShared(t *testing.T) {
	var inside, most atomic.Int32
	both := make(chan struct{})
	var once sync.Once
	count := NewTool(FunctionTool("count", "数一下。", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
		func(ctx context.Context, _ struct{}) (string, error) {
			n := inside.Add(1)
			defer inside.Add(-1)
			if n == 2 {
				once.Do(func() { close(both) })
			}
			for {
				if m := most.Load(); n <= m || most.CompareAndSwap(m, n) {
					break
				}
			}
			select { // wait for the other session's call, a while at most
			case <-both:
			case <-time.After(time.Second):
			case <-ctx.Done():
			}
			return "ok", nil
		})
	reply := func(n int, _ model.Prompt) modeltest.Reply {
		if n <= 2 { // each session's first request
			return modeltest.Calls(modeltest.Call(fmt.Sprint("c", n), "count", `{}`))
		}
		return modeltest.Answer("数好了。")
	}
	a, err := New(Config{Model: modeltest.NewFunc(t, reply), ModelName: "gpt-6-luna", Tools: []Tool{count}})
	if err != nil {
		t.Fatal(err)
	}
	x := runAsync(t.Context(), start(t, a), "数一下")
	y := runAsync(t.Context(), start(t, a), "数一下")
	for _, c := range []<-chan ran{x, y} {
		if r := waitFor(t, "end of Run", c); r.err != nil {
			t.Fatal(r.err)
		}
	}
	if most.Load() != 2 {
		t.Errorf("at most %d call of count ran at once, want 2", most.Load())
	}
}
