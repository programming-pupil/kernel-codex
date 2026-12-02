package modeltest

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Lesson 17: a test that interrupts a turn, or steers into it, needs the
// reply to stop at a known point and stay there: the model still writing,
// part of its reply out. Sleeping until it is "probably" there makes a
// test slow and, now and then, wrong. A Gate holds the reply instead, at
// either layer: modeltest's stream, apitest's server. Codex gates its
// replies the same way, one oneshot channel per chunk
// (core/tests/common/streaming_sse.rs).

// Gate holds one reply before one of its events until the test opens it.
// Make it with NewGate, put it in a reply with Reply.Hold. A gate holds
// one reply only: once passed, it stays open.
//
// Reached says how far the reply has been written, not how far the turn
// has read it: between the two lie the reader's buffer (model.Feed) and,
// at the HTTP layer, a socket. A test that acts on what the turn has taken
// in waits for the turn's event as well (kcodextest's WaitFor).
type Gate struct {
	reached, open chan struct{}
	reachOnce     sync.Once
	openOnce      sync.Once
}

// NewGate returns a closed gate.
func NewGate() *Gate {
	return &Gate{reached: make(chan struct{}), open: make(chan struct{})}
}

// Hold returns r held before event i until g opens: the events before i
// are out, the rest wait. Hold(0, g) holds it before the first event (the
// request has arrived, nothing has come back), Hold(len(r.Events), g)
// after the last, before the stream ends.
func (r Reply) Hold(i int, g *Gate) Reply {
	r.Gate, r.GateAt = g, i
	return r
}

// Reached is closed once the reply gets to the gate.
func (g *Gate) Reached() <-chan struct{} { return g.reached }

// Wait fails the test unless the reply gets to the gate within a few
// seconds; under testing/synctest, a few seconds of the fake clock.
func (g *Gate) Wait(t testing.TB) {
	t.Helper()
	select {
	case <-g.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("modeltest: the reply never got to the gate")
	}
}

// Open lets the reply go on. Opening it again does nothing.
func (g *Gate) Open() { g.openOnce.Do(func() { close(g.open) }) }

// Pass is what a fake does at the gate: it says the reply got there, then
// waits for the test to open it, or for ctx, the request's, to end.
func (g *Gate) Pass(ctx context.Context) error {
	g.reachOnce.Do(func() { close(g.reached) })
	select {
	case <-g.open:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
