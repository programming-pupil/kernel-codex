package session

import (
	"context"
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
