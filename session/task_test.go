package session

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// noteTask is a kind of task made up for these tests. The moment it runs,
// it reports a Noted event; it records its input as a user message, and
// is done. The session runs it the way it runs any other task.
type noteTask struct{}

// Noted is noteTask's event.
type Noted struct{ Text string }

func (Noted) isMsg() {}

func (noteTask) kind() taskKind { return "note" }

func (noteTask) run(_ context.Context, tc *turnContext, input string) (engine.Result, error) {
	tc.emit(Noted{input})
	tc.history.Record(codexapi.UserMessage(input))
	return engine.Result{LastMessage: input}, nil
}

// TestTaskEvents: any task's turn is TurnStarted, what the task reports,
// TurnComplete, in that order, and nothing after; then the slot is free
// for the next. A task that reports the moment it runs races TurnStarted,
// and a race shows up only now and then: 8 sessions at once, 200 turns
// each, under go test -race, which shuffles goroutines more.
func TestTaskEvents(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { taskEvents(t, 200) })
	}
	wg.Wait()
}

// taskEvents runs noteTasks one after another in a session of its own,
// and checks the events of each.
func taskEvents(t *testing.T, turns int) {
	ctx := t.Context()
	s := Start(ctx, config(modeltest.New(t)))
	read := func() string {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		ev, err := s.NextEvent(ctx)
		if err != nil {
			return err.Error()
		}
		return describe(ev)
	}
	read() // SessionConfigured
	for i := range turns {
		start, err := s.start(ctx, noteTask{}, fmt.Sprintf("note %d", i+1))
		if err != nil || start.TurnID != fmt.Sprint(i+1) {
			t.Errorf("start = %+v, %v; want turn %d", start, err, i+1)
			return
		}
		for j, w := range []string{"session.TurnStarted", "session.Noted", "session.TurnComplete"} {
			if got := read(); got != start.TurnID+" "+w {
				t.Errorf("turn %s, event %d = %s, want %s %s", start.TurnID, j, got, start.TurnID, w)
				return
			}
		}
	}
	if err := s.ShutdownAndWait(ctx); err != nil {
		t.Error(err)
	}
	if got, want := read(), fmt.Sprint(turns+1)+" session.ShutdownComplete"; got != want {
		t.Errorf("after the last turn = %s, want %s", got, want)
	}
}

// TestTaskOneSlot: the one slot is for every kind of task. While a
// regular turn runs, a noteTask starts nothing: NotIdle, as user input.
func TestTaskOneSlot(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好。")))
	s := Start(t.Context(), config(g))
	first, err := s.StartTurn(t.Context(), "第一个问题")
	if err != nil || first.TurnID == "" {
		t.Fatalf("StartTurn = %+v, %v", first, err)
	}
	<-g.arrived
	second := within(t, "start a noteTask", func() TurnStart {
		r, err := s.start(t.Context(), noteTask{}, "记一笔")
		if err != nil {
			t.Error(err)
		}
		return r
	})
	if second.NotStarted != NotIdle {
		t.Errorf("noteTask while a turn runs = %+v, want NotIdle", second)
	}
	close(g.gate)
	complete(t, s, first.TurnID)
}

// TestTasksShareHistory: tasks of different kinds, one after another,
// write one history. The regular turn's request carries the note recorded
// before it.
func TestTasksShareHistory(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("记下了。"))
	s := Start(t.Context(), config(m))
	note, err := s.start(t.Context(), noteTask{}, "备忘：42")
	if err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, note.TurnID); done.Err != nil || done.Result.LastMessage != "备忘：42" {
		t.Errorf("noteTask's TurnComplete = %+v", done)
	}
	ask, err := s.StartTurn(t.Context(), "备忘里是几？")
	if err != nil || ask.TurnID != "2" {
		t.Fatalf("StartTurn after the note = %+v, %v; want turn 2", ask, err)
	}
	complete(t, s, ask.TurnID)
	in := m.Prompts()[0].Input
	if len(in) != 3 || in[1].Content[0].Text != "备忘：42" || in[2].Content[0].Text != "备忘里是几？" {
		t.Errorf("request = %d items; want developer, the note, the question", len(in))
	}
}
