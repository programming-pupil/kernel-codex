package session

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// lookup is the one tool of these tests: it answers at once.
var lookup = codexapi.Tool{Type: "function", Name: "lookup", Parameters: []byte(`{"type":"object"}`)}

func config(m model.Model) Config {
	return Config{
		Engine: engine.Config{
			Model:     m,
			ModelName: "gpt-6-luna",
			Tools:     []codexapi.Tool{lookup},
			RunTool: func(_ context.Context, call codexapi.Item) string {
				return "found " + call.Arguments
			},
		},
		Instructions: "回答只用一句话。",
	}
}

// gated holds every request until the test opens the gate, or the
// request's context ends: a model that is still thinking.
type gated struct {
	model.Model
	arrived chan struct{} // a request has come in
	gate    chan struct{} // closed to let requests through
}

func gate(m model.Model) *gated {
	return &gated{Model: m, arrived: make(chan struct{}, 100), gate: make(chan struct{})}
}

func (g *gated) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	g.arrived <- struct{}{}
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return g.Model.Stream(ctx, p)
}

// within fails the test unless f returns within a second.
func within[T any](t *testing.T, what string, f func() T) T {
	t.Helper()
	got := make(chan T, 1)
	go func() { got <- f() }()
	select {
	case v := <-got:
		return v
	case <-time.After(time.Second):
		t.Fatalf("%s: still waiting after a second", what)
		var zero T
		return zero
	}
}

// next reads the next event, failing the test if it takes over a minute:
// some come after real work, a wide picture made smaller, which takes a busy
// machine over a second under the race detector.
func next(t *testing.T, s *Session) Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ev, err := unspent(ctx, s)
	if err != nil {
		t.Fatalf("NextEvent: %v", err)
	}
	return ev
}

// unspent is the next event that is not a Spent: what a request cost is for the
// tests of Lesson 89.
func unspent(ctx context.Context, s *Session) (Event, error) {
	for {
		ev, err := s.NextEvent(ctx)
		if _, spent := ev.Msg.(Spent); err != nil || !spent {
			return ev, err
		}
	}
}

// complete reads events up to the TurnComplete of turn id, and returns it.
func complete(t *testing.T, s *Session, id string) TurnComplete {
	t.Helper()
	for {
		ev := next(t, s)
		if done, ok := ev.Msg.(TurnComplete); ok && ev.ID == id {
			return done
		}
	}
}

// describe is an event in one line: its id and its kind.
func describe(ev Event) string {
	switch m := ev.Msg.(type) {
	case TurnEvent:
		return fmt.Sprintf("%s %T", ev.ID, m.Event)
	default:
		return fmt.Sprintf("%s %T", ev.ID, m)
	}
}

// TestSessionFirstEvent: a session's first event is SessionConfigured,
// answering no submission.
func TestSessionFirstEvent(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	ev := next(t, s)
	got, ok := ev.Msg.(SessionConfigured)
	if !ok || ev.ID != "" {
		t.Fatalf("first event = %s, want SessionConfigured with id \"\"", describe(ev))
	}
	if got.Model != "gpt-6-luna" || len(got.Tools) != 1 || got.Tools[0] != "lookup" {
		t.Errorf("SessionConfigured = %+v", got)
	}
}

// TestSessionTurn: StartTurn answers with the turn's id at once; the
// turn's events follow on the queue, each with that id, TurnStarted first
// and TurnComplete last.
func TestSessionTurn(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"go"}`)),
		modeltest.Answer("Go 1.25。"),
	)
	s := Start(t.Context(), config(m))
	next(t, s) // SessionConfigured
	start, err := s.StartTurn(t.Context(), "要求哪个 Go 版本？")
	if err != nil || start.TurnID != "1" || start.NotStarted != "" {
		t.Fatalf("StartTurn = %+v, %v; want turn 1", start, err)
	}
	want := []string{
		"1 session.TurnStarted",
		"1 engine.RequestSent", "1 engine.ReplyReceived", "1 engine.ToolStarted", "1 engine.ToolDone",
		"1 engine.RequestSent", "1 engine.ReplyReceived",
		"1 session.TurnComplete",
	}
	var last Event
	for i, w := range want {
		last = next(t, s)
		if got := describe(last); got != w {
			t.Fatalf("event %d = %s, want %s", i, got, w)
		}
	}
	done := last.Msg.(TurnComplete)
	if done.Err != nil || done.Result.Requests != 2 || done.Result.LastMessage != "Go 1.25。" {
		t.Errorf("TurnComplete = %+v", done)
	}
}

// TestSessionNotIdle: while a turn runs, StartTurn answers at once that it
// started nothing. The loop is not stuck in the turn: it is free to take
// the next submission.
func TestSessionNotIdle(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("也好。")))
	s := Start(t.Context(), config(g))
	first, err := s.StartTurn(t.Context(), "第一个问题")
	if err != nil || first.TurnID == "" {
		t.Fatalf("StartTurn = %+v, %v", first, err)
	}
	<-g.arrived // the model is thinking
	second := within(t, "a second StartTurn", func() TurnStart {
		r, err := s.StartTurn(t.Context(), "第二个问题")
		if err != nil {
			t.Error(err)
		}
		return r
	})
	if second.NotStarted != NotIdle || second.TurnID != "" {
		t.Errorf("second StartTurn = %+v, want NotIdle", second)
	}
	close(g.gate)
	if done := complete(t, s, first.TurnID); done.Err != nil {
		t.Errorf("turn %s failed: %v", first.TurnID, done.Err)
	}
	// Idle again: a new turn starts.
	third, err := s.StartTurn(t.Context(), "第三个问题")
	if err != nil || third.TurnID != "3" {
		t.Fatalf("StartTurn after the turn = %+v, %v; want turn 3", third, err)
	}
	if done := complete(t, s, third.TurnID); done.Err != nil {
		t.Errorf("turn 3 failed: %v", done.Err)
	}
}

// TestSessionOneHistory: the turns of a session share one history; the
// second turn's request carries the first turn.
func TestSessionOneHistory(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("记住了。"), modeltest.Answer("42。"))
	s := Start(t.Context(), config(m))
	for _, q := range []string{"记住 42。", "我让你记住什么？"} {
		start, err := s.StartTurn(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		complete(t, s, start.TurnID)
	}
	prompts := m.Prompts()
	if n := len(prompts[1].Input); n != 4 {
		t.Fatalf("the second request has %d items, want 4: developer, user, answer, user", n)
	}
	if got := prompts[1].Input[1].Content[0].Text; got != "记住 42。" {
		t.Errorf("item 1 of the second request = %q, want the first question", got)
	}
}

// TestSessionContextEnds: when the session's context ends, the turn
// running stops, with TurnAborted, and the session is over: the queue is
// closed, and StartTurn says so.
func TestSessionContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g := gate(modeltest.New(t)) // the gate never opens
	s := Start(ctx, config(g))
	start, err := s.StartTurn(ctx, "想想")
	if err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	cancel()
	if r := aborted(t, s, start.TurnID).Reason; r != Interrupted {
		t.Errorf("TurnAborted.Reason = %q, want %q", r, Interrupted)
	}
	if ev := next(t, s); ev.ID != "" || ev.Msg != (ShutdownComplete{}) {
		t.Errorf("after TurnAborted = %s, want ShutdownComplete answering no submission", describe(ev))
	}
	if _, err := s.NextEvent(t.Context()); !errors.Is(err, ErrClosed) {
		t.Errorf("NextEvent after the last event = %v, want ErrClosed", err)
	}
	if _, err := s.StartTurn(t.Context(), "还在吗？"); !errors.Is(err, ErrClosed) {
		t.Errorf("StartTurn after the end = %v, want ErrClosed", err)
	}
}

// TestSessionContextEndsReportFirst: the session's context ends, and the
// turn it stopped has reported by the time the loop looks: both are there
// to take, and either may be taken first. The turn was stopped all the
// same: TurnAborted, and the marker is in the history.
func TestSessionContextEndsReportFirst(t *testing.T) {
	for range 20 { // select picks one of the two at random
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			g := gate(modeltest.New(t)) // the gate never opens
			s := Start(ctx, config(g))
			start, err := s.StartTurn(ctx, "想想")
			if err != nil {
				t.Fatal(err)
			}
			<-g.arrived
			busy := make(chan settingsAnswer) // no room: the loop waits on it
			s.sq <- submission{id: "busy", settings: &settingsChange{reply: busy}}
			synctest.Wait()
			cancel()
			synctest.Wait() // the turn has reported
			<-busy
			if r := aborted(t, s, start.TurnID).Reason; r != Interrupted {
				t.Errorf("TurnAborted.Reason = %q, want %q", r, Interrupted)
			}
			<-s.done
			items := s.history.ForPrompt()
			if last := items[len(items)-1]; len(last.Content) != 1 || last.Content[0].Text != turnAbortedMarker {
				t.Errorf("the history ends with %+v, want the marker", last)
			}
		})
	}
}

// TestShutdown: Shutdown stops the turn running, as Interrupt does;
// TurnAborted comes first, then ShutdownComplete with the Shutdown's id,
// the last event. After it, every submission gets ErrClosed, and so does
// NextEvent.
func TestShutdown(t *testing.T) {
	g := gate(modeltest.New(t)) // the gate never opens
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	id, err := s.Submit(t.Context(), Shutdown{})
	if err != nil || id != "2" {
		t.Fatalf("Submit(Shutdown) = %q, %v; want id 2", id, err)
	}
	want := []string{
		"1 session.TurnStarted", "1 engine.RequestSent",
		"1 session.TurnAborted", "2 session.ShutdownComplete",
	}
	for i, w := range want {
		ev := next(t, s)
		if got := describe(ev); got != w {
			t.Fatalf("event %d = %s, want %s", i, got, w)
		}
		if a, ok := ev.Msg.(TurnAborted); ok && a.Reason != Interrupted {
			t.Errorf("TurnAborted.Reason = %q, want %q", a.Reason, Interrupted)
		}
	}
	if _, err := s.NextEvent(t.Context()); !errors.Is(err, ErrClosed) {
		t.Errorf("NextEvent after ShutdownComplete = %v, want ErrClosed", err)
	}
	if _, err := s.Submit(t.Context(), Shutdown{}); !errors.Is(err, ErrClosed) {
		t.Errorf("Submit after the end = %v, want ErrClosed", err)
	}
	if _, err := s.StartTurn(t.Context(), "还在吗？"); !errors.Is(err, ErrClosed) {
		t.Errorf("StartTurn after the end = %v, want ErrClosed", err)
	}
}

// TestShutdownAndWait: it returns once the loop has stopped, and again,
// at once, on a session that is over.
func TestShutdownAndWait(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	for range 2 {
		if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
			t.Fatal(err)
		}
	}
	for _, w := range []string{" session.SessionConfigured", "1 session.ShutdownComplete"} {
		if got := describe(next(t, s)); got != w {
			t.Errorf("event = %s, want %s", got, w)
		}
	}
}

// TestSubmitWaitsWhenFull: with the loop busy, the queue takes 512
// submissions; the next one waits, until its context ends. The queue
// pushes back on a client that sends too fast.
func TestSubmitWaitsWhenFull(t *testing.T) {
	s := &Session{sq: make(chan submission, SubmissionCapacity), done: make(chan struct{})} // no loop reads it
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for i := range SubmissionCapacity {
		if _, err := s.Submit(ctx, Shutdown{}); err != nil {
			t.Fatalf("submission %d: %v", i+1, err)
		}
	}
	ctx, cancel = context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Submit(ctx, Shutdown{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("submission 513 = %v, want it to wait until the deadline", err)
	}
}
