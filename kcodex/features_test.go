package kcodex

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestNewFeatures: Config.Features turns the facade's two features off, or
// on; a key that is no feature's is an error.
func TestNewFeatures(t *testing.T) {
	for _, c := range []struct {
		name             string
		features         map[string]bool
		instant, offline bool
	}{
		{"defaults", nil, true, true},
		{"instant_interrupt off", map[string]bool{"instant_interrupt": false}, false, true},
		{"unbounded_connection_retries off", map[string]bool{"unbounded_connection_retries": false}, true, false},
		{"both on", map[string]bool{"instant_interrupt": true, "unbounded_connection_retries": true}, true, true},
	} {
		a, err := New(Config{Model: modeltest.New(t), ModelName: "m", Features: c.features})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if a.cfg.InstantInterrupt != c.instant || (a.cfg.Engine.Retry.Offline != nil) != c.offline {
			t.Errorf("%s: InstantInterrupt %v, Offline set %v; want %v, %v", c.name,
				a.cfg.InstantInterrupt, a.cfg.Engine.Retry.Offline != nil, c.instant, c.offline)
		}
		if a.cfg.Engine.Retry.Max != DefaultMaxRetries {
			t.Errorf("%s: Max %d", c.name, a.cfg.Engine.Retry.Max)
		}
	}
	_, err := New(Config{Model: modeltest.New(t), ModelName: "m", Features: map[string]bool{"fast_mode": true}})
	if err == nil || !strings.Contains(err.Error(), `no feature is called "fast_mode"`) {
		t.Errorf("an unknown feature: %v", err)
	}
}

// TestNewProcessMode: Config.ProcessMode picks when a reply's items are
// taken up; "" is streaming, Codex's default.
func TestNewProcessMode(t *testing.T) {
	for mode, want := range map[string]engine.ProcessMode{
		"": engine.Streaming, ProcessStreaming: engine.Streaming, ProcessAfterCompleteResponse: engine.AfterComplete,
	} {
		a, err := New(Config{Model: modeltest.New(t), ModelName: "m", ProcessMode: mode})
		if err != nil {
			t.Fatalf("%q: %v", mode, err)
		}
		if a.cfg.Engine.Process != want {
			t.Errorf("%q: Process %v, want %v", mode, a.cfg.Engine.Process, want)
		}
	}
	_, err := New(Config{Model: modeltest.New(t), ModelName: "m", ProcessMode: "stream"})
	if err == nil || !strings.Contains(err.Error(), `Config.ProcessMode is "stream"`) {
		t.Errorf("a bad mode: %v", err)
	}
}

// TestSteerWithoutInstantInterrupt: with instant_interrupt off, input
// steered into a turn waits for the reply on its way, as in Lesson 12:
// the second request goes out once the first reply is done.
func TestSteerWithoutInstantInterrupt(t *testing.T) {
	m := newHolding(modeltest.New(t, modeltest.Answer("我先写个提纲……"), modeltest.Answer("好，只写一句。")))
	a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Features: map[string]bool{"instant_interrupt": false}})
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	got := runAsync(t.Context(), s, "写一篇长文。")
	waitFor(t, "request", m.arrived)
	steerOnceRunning(t, s, "只要一句。")
	select {
	case <-m.arrived:
		t.Fatal("a second request before the first reply is done")
	case <-time.After(100 * time.Millisecond):
	}
	close(m.finish)
	waitFor(t, "second request", m.arrived)
	r := waitFor(t, "end of Run", got)
	if r.err != nil || r.res.LastMessage != "好，只写一句。" || r.res.Requests != 2 {
		t.Fatalf("Run: %+v, %v", r.res, r.err)
	}
}

// steerOnceRunning steers text into the turn s's Run is running. Run learns
// the turn's id once the turn has started, and the model may be asked
// before that: till then Steer says ErrNoTurn and does nothing, so it is
// asked again.
func steerOnceRunning(t *testing.T, s *Session, text string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		err := s.Steer(t.Context(), text)
		if err == nil {
			return
		}
		if !errors.Is(err, ErrNoTurn) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
}
