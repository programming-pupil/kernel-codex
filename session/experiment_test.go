package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// clocked is a model that notes when each request comes in.
type clocked struct {
	model.Model
	start time.Time
	mu    sync.Mutex
	at    []time.Duration
}

func (c *clocked) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	c.mu.Lock()
	c.at = append(c.at, time.Since(c.start))
	c.mu.Unlock()
	return c.Model.Stream(ctx, p)
}

func (c *clocked) times() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var s []string
	for _, d := range c.at {
		s = append(s, fmt.Sprintf("%3dms", d.Milliseconds()))
	}
	return strings.Join(s, "  ")
}

// stuck answers the first request, and holds the next until its context
// ends.
type stuck struct {
	model.Model
	second chan struct{} // closed when the second request comes in
	asked  bool
}

func (m *stuck) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if !m.asked { // one turn at a time: no lock needed
		m.asked = true
		return m.Model.Stream(ctx, p)
	}
	close(m.second)
	<-ctx.Done()
	return nil, ctx.Err()
}

// threeRounds is a turn of three requests: two tools, then the answer.
func threeRounds(t *testing.T) model.Model {
	return modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)),
		modeltest.Calls(modeltest.Call("call_2", "lookup", `{"q":"b"}`)),
		modeltest.Answer("好了。"),
	)
}

// slow is how long the slow client takes over each event: a screen to
// redraw, a socket to write to.
const slow = 50 * time.Millisecond

// TestSlowClient: a client that takes 50ms over each event. Called back
// by the engine, it holds up the engine: every request waits for the
// client to finish with the events before it. Behind the queues, the
// engine sends its three requests at once and is done; the client reads
// at its own pace.
func TestSlowClient(t *testing.T) {
	t.Run("callback", func(t *testing.T) {
		m := &clocked{Model: threeRounds(t), start: time.Now()}
		cfg := config(m).Engine
		cfg.Notify = func(engine.Event) { time.Sleep(slow) }
		var h history.History
		if _, err := engine.RunTurn(t.Context(), cfg, &h, "查两样东西"); err != nil {
			t.Fatal(err)
		}
		done := time.Since(m.start)
		t.Logf("requests at %s; turn over at %3dms", m.times(), done.Milliseconds())
		if m.at[2] < 8*slow {
			t.Errorf("request 3 at %v: the engine did not wait for the client", m.at[2])
		}
	})
	t.Run("queues", func(t *testing.T) {
		m := &clocked{Model: threeRounds(t), start: time.Now()}
		s := Start(t.Context(), config(m))
		next(t, s) // SessionConfigured
		start, err := s.StartTurn(t.Context(), "查两样东西")
		if err != nil {
			t.Fatal(err)
		}
		var n int
		for {
			ev := next(t, s)
			n++
			time.Sleep(slow)
			if _, ok := ev.Msg.(TurnComplete); ok && ev.ID == start.TurnID {
				break
			}
		}
		t.Logf("requests at %s; client read %d events, the last at %3dms", m.times(), n, time.Since(m.start).Milliseconds())
		if m.at[2] > 4*slow {
			t.Errorf("request 3 at %v: the engine waited for the client", m.at[2])
		}
	})
}

// TestShutdownWithoutReading: a client that never reads an event can
// still shut the session down. The turn has 600 events to report and
// nobody reads them; it reports them all, so it can stop, and Shutdown is
// done at once. With a limit on the event queue, the turn would wait for
// room that never comes, Shutdown would wait for the turn, and the client
// for Shutdown.
func TestShutdownWithoutReading(t *testing.T) {
	var calls []codexapi.Item
	for i := range 300 { // 300 calls: a ToolStarted and a ToolDone each
		calls = append(calls, modeltest.Call(fmt.Sprintf("call_%d", i), "lookup", `{}`))
	}
	m := &stuck{Model: modeltest.New(t, modeltest.Calls(calls...)), second: make(chan struct{})}
	s := Start(t.Context(), config(m))
	if _, err := s.StartTurn(t.Context(), "查 300 样东西"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.second: // 300 calls run, 600 events reported; request 2 never gets an answer
	case <-time.After(time.Second): // the turn is stuck before that: Shutdown must still do
	}
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	t.Logf("shut down with %d events never read", s.events.len())
}

// limit is room for a number of turns at a time, shared by whoever is
// given its admit: sessions of one user, say. When it is full, it says so
// rather than wait for room, as Codex asks of its hosts
// (AgentLimitReached).
type limit struct {
	mu   sync.Mutex
	free int
}

var errLimitReached = errors.New("agent limit reached")

func (l *limit) admit(context.Context, string) (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.free == 0 {
		return nil, errLimitReached
	}
	l.free--
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.free++
	}, nil
}

// TestSharedLimit: two sessions share room for one turn. While A's turn
// runs, B's turn is refused: its TurnComplete says so, its model is asked
// nothing, and its question is in its history all the same. Once A's turn
// is over, B asks again and gets in; its request carries both questions.
func TestSharedLimit(t *testing.T) {
	room := &limit{free: 1}
	ma := gate(modeltest.New(t, modeltest.Answer("A 答完了。")))
	cfgA := config(ma)
	cfgA.Admit = room.admit
	a := Start(t.Context(), cfgA)
	mb := modeltest.New(t, modeltest.Answer("B 答完了。"))
	cfgB := config(mb)
	cfgB.Admit = room.admit
	b := Start(t.Context(), cfgB)

	turnA, err := a.StartTurn(t.Context(), "A 的问题")
	if err != nil {
		t.Fatal(err)
	}
	<-ma.arrived // A holds the room; its model is thinking
	first, err := b.StartTurn(t.Context(), "B 的第一个问题")
	if err != nil {
		t.Fatal(err)
	}
	done := complete(t, b, first.TurnID)
	t.Logf("B while A runs: turn %s, %d requests, error: %v; B's history ends with %q",
		first.TurnID, done.Result.Requests, done.Err, lastRecord(b))
	if !errors.Is(done.Err, errLimitReached) || done.Result.Requests != 0 || lastRecord(b) != "B 的第一个问题" {
		t.Errorf("B's first turn = %+v, want refused, its question recorded", done)
	}
	close(ma.gate)
	complete(t, a, turnA.TurnID)
	second, err := b.StartTurn(t.Context(), "B 的第二个问题")
	if err != nil {
		t.Fatal(err)
	}
	done = complete(t, b, second.TurnID)
	prompts := mb.Prompts()
	var asked []string
	for _, it := range prompts[0].Input[1:] {
		asked = append(asked, it.Content[0].Text)
	}
	t.Logf("B once A is over: turn %s, %d request, error: %v; it carries %q",
		second.TurnID, done.Result.Requests, done.Err, asked)
	if done.Err != nil || len(prompts) != 1 || len(asked) != 2 || asked[0] != "B 的第一个问题" {
		t.Errorf("B's second turn = %+v, request %q; want both questions", done, asked)
	}
}

// TestSlowAdmission: room takes 2 s to come. The loop does not wait for
// it: a command submitted meanwhile is answered not idle at once, and
// Shutdown stops the turn still asking, in no time. The question is in
// the history all the same, before the marker.
func TestSlowAdmission(t *testing.T) {
	asked := make(chan struct{})
	cfg := config(modeltest.New(t))
	cfg.Admit = func(ctx context.Context, _ string) (func(), error) {
		close(asked)
		select {
		case <-time.After(2 * time.Second):
			return func() {}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	start := time.Now()
	turn, err := s.StartTurn(t.Context(), "想想")
	if err != nil {
		t.Fatal(err)
	}
	answered := time.Since(start)
	<-asked
	start = time.Now()
	id := shell(t, s, "true")
	ev := next(t, s)
	for ev.ID != id {
		ev = next(t, s)
	}
	busy := time.Since(start)
	start = time.Now()
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	shut := time.Since(start)
	ab := aborted(t, s, turn.TurnID)
	t.Logf("StartTurn answered in %v; the command answered %q in %v; Shutdown done in %v",
		answered.Round(time.Microsecond), describe(ev)+": "+fmt.Sprint(ev.Msg.(Error).Err), busy.Round(time.Microsecond), shut.Round(time.Microsecond))
	t.Logf("turn %s: aborted, %s; the history ends with %q, then the marker", turn.TurnID, ab.Reason, record(s, 2))
	if record(s, 2) != "想想" || record(s, 1) != turnAbortedMarker {
		t.Errorf("the history ends with %q, %q; want the question, the marker", record(s, 2), record(s, 1))
	}
}
