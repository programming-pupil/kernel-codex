package session

import (
	"context"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// lingering is gated, and slow to let go: once a request's context ends,
// it takes 20ms more to return, as a connection takes a moment to close.
type lingering struct{ *gated }

func (l lingering) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s, err := l.gated.Stream(ctx, p)
	if ctx.Err() != nil {
		time.Sleep(20 * time.Millisecond)
	}
	return s, err
}

// TestInterrupt: Interrupt stops the turn running, and only the turn. Its
// last event is TurnAborted, not TurnComplete; the session goes on, and
// the next turn's request carries what the stopped one left, the
// question.
func TestInterrupt(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	g := gate(m)
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived // the model is thinking
	id, err := s.Submit(t.Context(), Interrupt{})
	if err != nil || id != "2" {
		t.Fatalf("Submit(Interrupt) = %q, %v; want id 2", id, err)
	}
	want := []string{"1 session.TurnStarted", "1 engine.RequestSent", "1 session.TurnAborted"}
	var last Event
	for i, w := range want {
		last = next(t, s)
		if got := describe(last); got != w {
			t.Fatalf("event %d = %s, want %s", i, got, w)
		}
	}
	if r := last.Msg.(TurnAborted).Reason; r != Interrupted {
		t.Errorf("TurnAborted.Reason = %q, want %q", r, Interrupted)
	}
	close(g.gate)
	start, err := s.StartTurn(t.Context(), "换个问题")
	if err != nil || start.TurnID != "3" {
		t.Fatalf("StartTurn after Interrupt = %+v, %v; want turn 3", start, err)
	}
	for {
		ev := next(t, s)
		if ev.ID != "3" {
			t.Fatalf("after TurnAborted: %s, want only turn 3's events", describe(ev))
		}
		if done, ok := ev.Msg.(TurnComplete); ok {
			if done.Err != nil {
				t.Errorf("turn 3 failed: %v", done.Err)
			}
			break
		}
	}
	in := m.Prompts()[0].Input
	if got := in[1].Content[0].Text; got != "想想" {
		t.Errorf("item 1 of turn 3's request = %q, want the question stopped", got)
	}
	if got := in[len(in)-1].Content[0].Text; got != "换个问题" {
		t.Errorf("last item of turn 3's request = %q, want its question", got)
	}
}

// TestInterruptThenStart: a StartTurn submitted right after Interrupt
// starts a turn, though the turn stopped takes a moment to let go: the
// loop takes the StartTurn only once that turn has stopped.
func TestInterruptThenStart(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好的。")))
	s := Start(t.Context(), config(lingering{g}))
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	start, err := s.StartTurn(t.Context(), "换个问题")
	if err != nil || start.TurnID != "3" {
		t.Fatalf("StartTurn right after Interrupt = %+v, %v; want turn 3", start, err)
	}
	close(g.gate)
	if done := complete(t, s, "3"); done.Err != nil {
		t.Errorf("turn 3 failed: %v", done.Err)
	}
}

// TestInterruptIdle: with no turn running, Interrupt does nothing, and
// sends no event: the next event is the next turn's TurnStarted. Before
// any turn, and right after one.
func TestInterruptIdle(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))))
	next(t, s) // SessionConfigured
	for _, q := range []string{"第一个问题", "第二个问题"} {
		id, err := s.Submit(t.Context(), Interrupt{})
		if err != nil {
			t.Fatal(err)
		}
		start, err := s.StartTurn(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := describe(next(t, s)), start.TurnID+" session.TurnStarted"; got != want {
			t.Errorf("first event after Interrupt %s = %s, want %s", id, got, want)
		}
		complete(t, s, start.TurnID) // over before the next Interrupt
	}
}

// TestInterruptUserShell: Interrupt stops a user shell command at once,
// and only the command: ShellDone says it was aborted, TurnAborted ends
// its turn, and the next command runs.
func TestInterruptUserShell(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	id := shell(t, s, "sleep 30")
	next(t, s) // TurnStarted
	next(t, s) // ShellStarted
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	ev := next(t, s)
	if d, ok := ev.Msg.(ShellDone); !ok || ev.ID != id || d.ExitCode != -1 || d.Output != "command aborted by user" {
		t.Errorf("after Interrupt = %s %+v, want ShellDone, exit -1, command aborted by user", describe(ev), ev.Msg)
	}
	if got := describe(next(t, s)); got != id+" session.TurnAborted" {
		t.Errorf("then %s, want TurnAborted", got)
	}
	again := shell(t, s, "echo 还在")
	for {
		ev := next(t, s)
		if d, ok := ev.Msg.(ShellDone); ok && ev.ID == again {
			if d.ExitCode != 0 || d.Output != "还在\n" {
				t.Errorf("the next command: %+v", d)
			}
			break
		}
	}
}
