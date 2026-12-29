package kcodex

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/session"
)

// holding is a model still writing its first reply: that reply gives all
// but Completed, then holds until the test lets it finish, or the request
// ends. Later replies come whole. arrived says when each request comes in.
type holding struct {
	*modeltest.Model
	arrived chan struct{}
	finish  chan struct{} // closed to let the first reply finish
}

func newHolding(m *modeltest.Model) *holding {
	return &holding{Model: m, arrived: make(chan struct{}, 10), finish: make(chan struct{})}
}

func (h *holding) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s, err := h.Model.Stream(ctx, p)
	if err != nil {
		return nil, err
	}
	h.arrived <- struct{}{}
	if len(h.Prompts()) > 1 {
		return s, nil
	}
	return &held{Stream: s, ctx: ctx, finish: h.finish}, nil
}

type held struct {
	model.Stream
	ctx    context.Context
	finish <-chan struct{}
}

func (h *held) Recv() (codexapi.Event, error) {
	ev, err := h.Stream.Recv()
	if _, last := ev.(codexapi.Completed); last {
		select {
		case <-h.finish:
		case <-h.ctx.Done():
			return nil, h.ctx.Err()
		}
	}
	return ev, err
}

func agent(t *testing.T, m Model) *Agent {
	t.Helper()
	a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Instructions: "回答只用一句话。"})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func start(t *testing.T, a *Agent) *Session {
	t.Helper()
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// waitFor fails the test unless c gives a value within a second.
func waitFor[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(time.Second):
		t.Fatalf("no %s within a second", what)
		panic("unreachable")
	}
}

type ran struct {
	res Result
	err error
}

func runAsync(ctx context.Context, s *Session, prompt string) <-chan ran {
	c := make(chan ran, 1)
	go func() {
		res, err := s.Run(ctx, prompt, nil)
		c <- ran{res, err}
	}()
	return c
}

// TestRun: Run hands over the turn's events as they come, and returns its
// result once it is over.
func TestRun(t *testing.T) {
	s := start(t, agent(t, modeltest.New(t, modeltest.Answer("goroutine 是 Go 的轻量线程。"))))
	var kinds []string
	res, err := s.Run(t.Context(), "goroutine 是什么？", func(ev Event) {
		kinds = append(kinds, strings.TrimPrefix(fmt.Sprintf("%T", ev), "engine."))
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.TurnID == "" || res.LastMessage != "goroutine 是 Go 的轻量线程。" || res.Requests != 1 {
		t.Errorf("result %+v", res)
	}
	if got := strings.Join(kinds, " "); got != "RequestSent ItemReceived ReplyReceived" {
		t.Errorf("events %q", got)
	}
}

// TestZeroValues: the same failed request, twice. The session package's
// zero value ends the turn with the error; kcodex's sends the request
// again, as Codex does.
func TestZeroValues(t *testing.T) {
	busy := modeltest.Fail(&codexapi.APIError{StatusCode: 500, Message: "server busy"})

	low := session.Start(t.Context(), session.Config{Engine: engine.Config{Model: modeltest.New(t, busy), ModelName: "gpt-6-luna"}})
	defer func() { _ = low.ShutdownAndWait(context.Background()) }()
	st, err := low.StartTurn(t.Context(), "在吗？")
	if err != nil {
		t.Fatal(err)
	}
	for {
		ev, err := low.NextEvent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := ev.Msg.(session.TurnComplete); ok && ev.ID == st.TurnID {
			if c.Err == nil {
				t.Fatal("session's zero value: the turn did not fail")
			}
			break
		}
	}

	s := start(t, agent(t, modeltest.New(t, busy, modeltest.Answer("好了。"))))
	var retried bool
	res, err := s.Run(t.Context(), "在吗？", func(ev Event) {
		_, ok := ev.(Retrying)
		retried = retried || ok
	})
	if err != nil || res.Requests != 2 || !retried {
		t.Fatalf("kcodex's zero value: %+v, %v, retried %v; want 2 requests, the second answered", res, err, retried)
	}
}

// TestRunCtx: ctx ends while the model is still writing. Run interrupts the
// turn, waits for it to stop, and says so; the next Run finds the session
// idle, though the first reply never finished.
func TestRunCtx(t *testing.T) {
	m := newHolding(modeltest.New(t, modeltest.Answer("一半……"), modeltest.Answer("好了。")))
	s := start(t, agent(t, m))
	ctx, cancel := context.WithCancel(t.Context())
	got := runAsync(ctx, s, "写一篇长文。")
	waitFor(t, "request", m.arrived)
	cancel()
	r := waitFor(t, "end of Run", got)
	if !errors.Is(r.err, ErrInterrupted) || !errors.Is(r.err, context.Canceled) {
		t.Fatalf("Run: %v, want ErrInterrupted and context.Canceled", r.err)
	}
	res, err := s.Run(t.Context(), "那就一句话。", nil)
	if err != nil || res.LastMessage != "好了。" {
		t.Fatalf("next Run: %+v, %v", res, err)
	}
}

// TestRunCanceled: a ctx over before Run starts the turn starts nothing.
func TestRunCanceled(t *testing.T) {
	s := start(t, agent(t, modeltest.New(t)))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Run(ctx, "在吗？", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v, want context.Canceled", err)
	}
}

// TestRunAfterClose: a closed session runs no turn, and says so with an
// error a program can tell, though it imports kcodex alone.
func TestRunAfterClose(t *testing.T) {
	s := agent(t, modeltest.New(t)).Start(t.Context())
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(t.Context(), "在吗？", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Run: %v, want ErrClosed", err)
	}
	if err := s.Steer(t.Context(), "在吗？"); !errors.Is(err, ErrNoTurn) {
		t.Fatalf("Steer: %v, want ErrNoTurn", err)
	}
}

// TestRunWaits: a second Run on the session waits for the first: it does
// not fail because a turn runs, nor read the first one's events.
func TestRunWaits(t *testing.T) {
	m := newHolding(modeltest.New(t, modeltest.Answer("第一个。"), modeltest.Answer("第二个。")))
	s := start(t, agent(t, m))
	first := runAsync(t.Context(), s, "一")
	waitFor(t, "first request", m.arrived)
	second := runAsync(t.Context(), s, "二")
	select {
	case <-m.arrived:
		t.Fatal("the second turn started while the first ran")
	case r := <-second:
		t.Fatalf("the second Run returned while the first ran: %+v, %v", r.res, r.err)
	case <-time.After(50 * time.Millisecond):
	}
	close(m.finish)
	a, b := waitFor(t, "first Run", first), waitFor(t, "second Run", second)
	if a.err != nil || b.err != nil || a.res.LastMessage != "第一个。" || b.res.LastMessage != "第二个。" {
		t.Fatalf("first %+v %v; second %+v %v", a.res, a.err, b.res, b.err)
	}
	if a.res.TurnID == b.res.TurnID {
		t.Errorf("both turns are %s", a.res.TurnID)
	}
}

// TestRunOneReader: the first turn is over in the session, but its Run is
// still in its callback, with the turn's last event not read yet. A second
// Run waits for it: were it to read the events now, the first event it got
// would be that last one, which is not its turn's, and it would pass it by,
// and the first Run would wait for it forever.
func TestRunOneReader(t *testing.T) {
	s := start(t, agent(t, modeltest.New(t, modeltest.Answer("第一个。"), modeltest.Answer("第二个。"))))
	inCallback, goOn := make(chan struct{}), make(chan struct{})
	first := make(chan ran, 1)
	go func() {
		res, err := s.Run(t.Context(), "一", func(ev Event) {
			if _, ok := ev.(ReplyReceived); ok {
				close(inCallback)
				<-goOn
			}
		})
		first <- ran{res, err}
	}()
	waitFor(t, "first Run in its callback", inCallback)
	time.Sleep(20 * time.Millisecond) // the turn ends in the session meanwhile
	second := runAsync(t.Context(), s, "二")
	select {
	case r := <-second:
		t.Errorf("the second Run returned while the first was in its callback: %q, %v", r.res.LastMessage, r.err)
	case <-time.After(50 * time.Millisecond):
	}
	close(goOn)
	a := waitFor(t, "end of the first Run", first)
	b := waitFor(t, "end of the second Run", second)
	if a.err != nil || b.err != nil || a.res.LastMessage != "第一个。" || b.res.LastMessage != "第二个。" {
		t.Fatalf("first %+v %v; second %+v %v", a.res, a.err, b.res, b.err)
	}
}

// TestSteer: text steered in while the model writes goes out in the next
// request at once; with no Run, there is no turn to steer into.
func TestSteer(t *testing.T) {
	m := newHolding(modeltest.New(t, modeltest.Answer("我先写个提纲……"), modeltest.Answer("好，只写一句。")))
	s := start(t, agent(t, m))
	if err := s.Steer(t.Context(), "只要一句。"); !errors.Is(err, ErrNoTurn) {
		t.Fatalf("Steer with no Run: %v, want ErrNoTurn", err)
	}
	got := runAsync(t.Context(), s, "写一篇长文。")
	waitFor(t, "request", m.arrived)
	if err := s.Steer(t.Context(), "只要一句。"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second request", m.arrived) // the first reply was not waited for
	close(m.finish)
	r := waitFor(t, "end of Run", got)
	if r.err != nil || r.res.LastMessage != "好，只写一句。" || r.res.Requests != 2 {
		t.Fatalf("Run: %+v, %v", r.res, r.err)
	}
	input := m.Prompts()[1].Input
	if last := input[len(input)-1]; last.Role != "user" || last.Content[0].Text != "只要一句。" {
		t.Errorf("the second request ends with %+v, want the steered text", last)
	}
}

// TestCloseStopsRun: Close while a turn runs stops it; Run says it was
// interrupted, though its ctx goes on.
func TestCloseStopsRun(t *testing.T) {
	m := newHolding(modeltest.New(t, modeltest.Answer("一半……")))
	s := agent(t, m).Start(t.Context())
	got := runAsync(t.Context(), s, "写一篇长文。")
	waitFor(t, "request", m.arrived)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r := waitFor(t, "end of Run", got)
	if !errors.Is(r.err, ErrInterrupted) || errors.Is(r.err, context.Canceled) {
		t.Fatalf("Run: %v, want ErrInterrupted alone", r.err)
	}
}

// TestCallContext: the session says that a call is over at the very moment
// its time is up, which is when the session's own timer goes off: whichever
// timer is first, the call's ctx ended by its deadline. Before that, or with
// none, it was canceled.
func TestCallContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for i := range 500 {
			until := time.Now().Add(time.Second)
			session := time.NewTimer(time.Second)
			ctx, end := callContext(t.Context(), until)
			<-session.C
			end()
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatalf("the %dth time: %v, want the deadline", i+1, ctx.Err())
			}
		}
		for _, until := range []time.Time{{}, time.Now().Add(time.Second)} {
			ctx, end := callContext(t.Context(), until)
			end()
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Errorf("until %v, and over at once: %v, want canceled", until, ctx.Err())
			}
		}
	})
}
