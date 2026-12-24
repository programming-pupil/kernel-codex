package session

import (
	"context"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestInterruptFinisherHangs: a tool that says it finishes its calls
// itself (Lesson 49), and does not. The turn waits for it; the session
// does not: it is a task that does not heed ctx, left behind after the
// grace, and the next turn starts.
func TestInterruptFinisherHangs(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"x"}`)), modeltest.Answer("好的。"))
	cfg := config(m)
	running, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string {
		close(running)
		<-release
		return "too late"
	}
	cfg.Engine.FinishesOnCancel = func(string) bool { return true }
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	start, err := s.StartTurn(t.Context(), "查一下 x")
	if err != nil {
		t.Fatal(err)
	}
	<-running
	begin := time.Now()
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, start.TurnID)
	if took := time.Since(begin); took < interruptGrace || took > time.Second {
		t.Errorf("TurnAborted after %v, want the grace, %v, and a little more", took, interruptGrace)
	}
	again, err := s.StartTurn(t.Context(), "那算了")
	if err != nil || again.NotStarted != "" {
		t.Fatalf("StartTurn after TurnAborted = %+v, %v", again, err)
	}
	for {
		ev := next(t, s)
		if done, ok := ev.Msg.(TurnComplete); ok && ev.ID == again.TurnID {
			if done.Err != nil {
				t.Errorf("the next turn failed: %v", done.Err)
			}
			return
		}
	}
}
