package kcodex

import (
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 20 fixes a race in Run (Lesson 16): Run noted its turn's id for
// Steer only once StartTurn had returned, and by then the turn could be
// under way, the model already asked. A Steer in between found no id and
// said ErrNoTurn, though a Run was running. TestSteer hit it now and then,
// 136 times in 2000 runs with -race -cpu 1,4.
//
// TestSteerRightAfterStartTurn puts Steer in that gap every time: a gate
// holds Run between StartTurn and noting the id. In a synctest bubble,
// synctest.Wait returns once every other goroutine is blocked: by then
// Steer has either returned, or it is waiting for the id. It must wait.
func TestSteerRightAfterStartTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newHolding(modeltest.New(t, modeltest.Answer("我先写个提纲……"), modeltest.Answer("好，只写一句。")))
		s := start(t, agent(t, m))
		g := modeltest.NewGate()
		s.afterStartTurn = func() { _ = g.Pass(t.Context()) }
		got := runAsync(t.Context(), s, "写一篇长文。")
		g.Wait(t)                        // the turn has started; Run has not noted its id
		waitFor(t, "request", m.arrived) // and the model is writing
		steered := make(chan error, 1)
		go func() { steered <- s.Steer(t.Context(), "只要一句。") }()
		synctest.Wait()
		select {
		case err := <-steered:
			g.Open()
			t.Fatalf("Steer before Run noted the turn's id: %v; want it to wait for the id", err)
		default:
		}
		g.Open()
		if err := <-steered; err != nil {
			t.Fatal(err)
		}
		waitFor(t, "second request", m.arrived) // the first reply was not waited for
		close(m.finish)
		r := waitFor(t, "end of Run", got)
		if r.err != nil || r.res.LastMessage != "好，只写一句。" || r.res.Requests != 2 {
			t.Fatalf("Run: %+v, %v", r.res, r.err)
		}
	})
}
