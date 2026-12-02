package modeltest

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// The events before the gate come at once; the one at the gate waits for
// Open. A gate after the last event holds the end of the stream.
func TestGate(t *testing.T) {
	g1, g2 := NewGate(), NewGate()
	m := New(t, Answer("一").Hold(1, g1), Answer("二").Hold(3, g2))
	for _, g := range []*Gate{g1, g2} {
		s, err := m.Stream(context.Background(), model.Prompt{Model: "fake"})
		if err != nil {
			t.Fatal(err)
		}
		got := make(chan error, 1)
		go func() {
			var err error
			for err == nil {
				_, err = s.Recv()
			}
			got <- err
		}()
		g.Wait(t)
		select {
		case err := <-got:
			t.Fatalf("the stream ended at the gate: %v", err)
		default:
		}
		g.Open()
		if err := <-got; !errors.Is(err, io.EOF) {
			t.Errorf("err = %v", err)
		}
	}
}

// A request that ends while held ends the wait with its error.
func TestGateCanceled(t *testing.T) {
	g := NewGate()
	m := New(t, Answer("一").Hold(0, g))
	ctx, cancel := context.WithCancel(context.Background())
	s, err := m.Stream(ctx, model.Prompt{Model: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { <-g.Reached(); cancel() }()
	var ev codexapi.Event
	if ev, err = s.Recv(); !errors.Is(err, context.Canceled) {
		t.Errorf("Recv = %v, %v", ev, err)
	}
}
