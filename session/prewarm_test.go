package session

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 33: a warmup before the first turn, and the turn that takes it
// over.

// warming is a fake model that can get ready ahead: it notes each warmup,
// holds it at gate, if set, until the gate opens or the warmup is
// stopped, then returns err.
type warming struct {
	*modeltest.Model
	gate *modeltest.Gate
	err  error
	used *codexapi.Usage // what a warmup is billed: Lesson 89

	mu      sync.Mutex
	warmups []model.Prompt
	stopped atomic.Bool // a warmup was stopped at the gate
}

func (w *warming) Prewarm(ctx context.Context, p model.Prompt) (*model.Warmed, error) {
	p.Input = slices.Clone(p.Input)
	for i := range p.Input {
		p.Input[i].Notes = nil // not sent, as in modeltest's (Lesson 87)
	}
	w.mu.Lock()
	w.warmups = append(w.warmups, p)
	w.mu.Unlock()
	if w.gate != nil {
		if err := w.gate.Pass(ctx); err != nil {
			w.stopped.Store(true)
			return &model.Warmed{}, err
		}
	}
	return &model.Warmed{Usage: w.used}, w.err
}

func (w *warming) warmed() []model.Prompt {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.warmups)
}

func submit(t *testing.T, s *Session, op Op) {
	t.Helper()
	if _, err := s.Submit(t.Context(), op); err != nil {
		t.Fatal(err)
	}
}

// The warmup is the first request but for the user's message: the same
// model and tools, the instructions, a prewarm's metadata. The turn
// started while it is on its way waits for it, then sends.
func TestPrewarmFirstTurn(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。")), gate: modeltest.NewGate()}
	s := Start(t.Context(), config(m))
	next(t, s)
	submit(t, s, Prewarm{})
	m.gate.Wait(t)
	r, err := s.StartTurn(t.Context(), "你好")
	if err != nil {
		t.Fatal(err)
	}
	if ev := next(t, s); ev.ID != r.TurnID {
		t.Fatalf("event %s", describe(ev))
	}
	if n := len(m.Prompts()); n != 0 {
		t.Fatalf("%d requests went before the warmup was done", n)
	}
	m.gate.Open()
	if done := complete(t, s, r.TurnID); done.Err != nil {
		t.Fatal(done.Err)
	}

	warm := m.warmed()
	if len(warm) != 1 {
		t.Fatalf("%d warmups", len(warm))
	}
	w, p := warm[0], m.Prompts()[0]
	if got := kinds(w.Input); got != "developer" {
		t.Errorf("warmup input: %s", got)
	}
	if got := kinds(p.Input); got != "developer user" {
		t.Errorf("turn input: %s", got)
	}
	if w.Model != p.Model || !slices.EqualFunc(w.Tools, p.Tools, func(a, b codexapi.Tool) bool { return a.Name == b.Name }) {
		t.Errorf("warmup %s %v, turn %s %v: not the same model and tools", w.Model, w.Tools, p.Model, p.Tools)
	}
	if w.Meta == nil || w.Meta.Kind != model.KindPrewarm || w.Meta.TurnID != "" || w.Meta.SessionID != s.ID() {
		t.Errorf("warmup metadata %+v", w.Meta)
	}
	if pm := m.Metas()[0]; pm == nil || pm.Kind != "" || pm.TurnID != r.TurnID {
		t.Errorf("turn's metadata %+v", pm)
	}
}

// A warmup that never ends: the turn waits for it 15 seconds from its
// start, Codex's websocket_connect_timeout_ms, then stops it and sends.
func TestPrewarmWaitLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sentAt time.Time
		m := &warming{gate: modeltest.NewGate()}
		m.Model = modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply {
			sentAt = time.Now()
			return modeltest.Answer("好。")
		})
		s := Start(t.Context(), config(m))
		start := time.Now()
		submit(t, s, Prewarm{})
		time.Sleep(3 * time.Second) // the fake clock: the user types
		r, err := s.StartTurn(t.Context(), "你好")
		if err != nil {
			t.Fatal(err)
		}
		for {
			ev, err := s.NextEvent(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if done, ok := ev.Msg.(TurnComplete); ok && ev.ID == r.TurnID {
				if done.Err != nil {
					t.Fatal(done.Err)
				}
				break
			}
		}
		if waited := sentAt.Sub(start); waited != DefaultPrewarmWait {
			t.Errorf("the request went %v after the warmup started, want %v", waited, DefaultPrewarmWait)
		}
		synctest.Wait() // the turn does not wait for the warmup to see that it is stopped
		if !m.stopped.Load() {
			t.Error("the warmup was not stopped")
		}
		_ = s.ShutdownAndWait(t.Context())
	})
}

// Interrupted while it waits for the warmup, the turn sends nothing; the
// user's words are in the history, with the marker, and the warmup is
// stopped. The next turn sends them, with no warmup to wait for.
func TestPrewarmInterrupted(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。")), gate: modeltest.NewGate()}
	s := Start(t.Context(), config(m))
	next(t, s)
	submit(t, s, Prewarm{})
	m.gate.Wait(t)
	r, err := s.StartTurn(t.Context(), "你好")
	if err != nil {
		t.Fatal(err)
	}
	next(t, s) // TurnStarted
	submit(t, s, Interrupt{})
	aborted(t, s, r.TurnID)
	// The turn stops the warmup and goes on without waiting for it to end
	// (Codex aborts the task the same way): it ends a moment later.
	for deadline := time.Now().Add(5 * time.Second); !m.stopped.Load() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if !m.stopped.Load() {
		t.Error("the warmup was not stopped")
	}
	startTurn(t, s, "在吗")
	if got := kinds(m.Prompts()[0].Input); got != "developer user user user" {
		t.Fatalf("the next turn sent %s, want the instructions, the words, the marker, the new words", got)
	}
}

// A warmup that failed: the turn goes on as if there had been none.
func TestPrewarmFailed(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。")), err: errors.New("handshake refused")}
	s := Start(t.Context(), config(m))
	next(t, s)
	submit(t, s, Prewarm{})
	startTurn(t, s, "你好")
	if n := len(m.warmed()); n != 1 {
		t.Fatalf("%d warmups", n)
	}
}

// Prewarm does nothing while a warmup is on its way, or while a turn runs.
func TestPrewarmOnlyWhenIdle(t *testing.T) {
	g := modeltest.NewGate()
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。").Hold(0, g)), gate: modeltest.NewGate()}
	s := Start(t.Context(), config(m))
	next(t, s)
	submit(t, s, Prewarm{})
	submit(t, s, Prewarm{})
	m.gate.Wait(t)
	// The loop answers in order: once the turn has started, it has taken both.
	// The second came while the first was on its way, then.
	r, err := s.StartTurn(t.Context(), "你好")
	if err != nil {
		t.Fatal(err)
	}
	m.gate.Open()
	g.Wait(t) // the turn's request is out
	submit(t, s, Prewarm{})
	// Once it says that the session is busy, it has taken that one, too.
	if busy, _ := s.StartTurn(t.Context(), "再来"); busy.NotStarted != NotIdle {
		t.Fatalf("StartTurn while busy: %+v", busy)
	}
	g.Open()
	complete(t, s, r.TurnID)
	if n := len(m.warmed()); n != 1 {
		t.Fatalf("%d warmups, want 1", n)
	}
}

// On a model that reads configuration_update items, the warmup pins the
// effort: a change before the first turn goes as an item, and the turn
// sends the warmup's effort, so it can carry on from it. Codex's test
// reasoning_effort_override_websocket_prewarm_preserves_baseline.
func TestPrewarmPinsEffort(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("一。"))}
	cfg := catalogConfig(m.Model)
	cfg.Engine.Model = m
	cfg.Engine.ModelName = "gpt-6.2-sol"
	s := Start(t.Context(), cfg)
	next(t, s)
	submit(t, s, Prewarm{})
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("high")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第一轮")
	w := m.warmed()
	if len(w) != 1 || w[0].Reasoning == nil || w[0].Reasoning.Effort != "low" {
		t.Fatalf("warmups %+v, want one with the model's effort, low", w)
	}
	if got, want := sent(m.Model), []string{"gpt-6.2-sol/low//low/"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q: the warmup's effort", got, want)
	}
	if got := kinds(m.Prompts()[0].Input); got != "developer user update:high" {
		t.Errorf("input %s, want the change as an item", got)
	}
}

// Shutdown stops a warmup on its way and waits for it to end.
func TestShutdownStopsPrewarm(t *testing.T) {
	m := &warming{Model: modeltest.New(t), gate: modeltest.NewGate()}
	s := Start(t.Context(), config(m))
	submit(t, s, Prewarm{})
	m.gate.Wait(t)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !m.stopped.Load() {
		t.Error("the warmup was not stopped")
	}
}
