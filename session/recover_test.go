package session

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 40: RecoverTurn.

// suspendIn runs a session with cfg, writing a file of its own, and
// suspends its first turn, with input, while the model thinks: the
// model never answers. It returns the file's path.
func suspendIn(t *testing.T, cfg Config, input string) string {
	t.Helper()
	g := gate(cfg.Engine.Model) // the gate never opens
	cfg.Engine.Model = g
	cfg.Rollout, _ = lockedRollout(t)
	s := Start(t.Context(), cfg)
	start, err := s.StartTurn(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != start.TurnID {
		t.Fatalf("Suspend = %+v, %v; want turn %s suspended", out, err, start.TurnID)
	}
	suspended(t, s, start.TurnID)
	return cfg.Rollout.Path()
}

// programs is the access program each request m received asks for.
func programs(m *modeltest.Model) []string {
	var out []string
	for _, p := range m.Prompts() {
		out = append(out, p.AccessProgram)
	}
	return out
}

// TestRecoverTurn: turn 1 was suspended; the session is resumed from its
// file, and the turn goes on under its id: the file says it started
// twice, and ended once. Its request has the user's
// input once, as the last message: nothing new goes in. It asks for the
// access program it started with, standard, by name; the session,
// started without one, works out Daybreak's blue, and its next turn asks
// for that: what the turn started with is its own. It cannot go on
// twice, and no other turn can go on in its place.
func TestRecoverTurn(t *testing.T) {
	first := accessConfig(modeltest.New(t))
	first.Access.Program = std
	path := suspendIn(t, first, "把 go.mod 读一遍")

	m := modeltest.New(t, modeltest.Answer("读完了。"), modeltest.Answer("一句话。"))
	s, r := resume(t, path, accessConfig(m))
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })
	if r.Open() != "1" {
		t.Fatalf("Open() = %q, want 1", r.Open())
	}
	if _, err := s.RecoverTurn(t.Context(), "2"); !errors.Is(err, ErrNotRecoverable) {
		t.Fatalf("RecoverTurn(2): %v, want ErrNotRecoverable", err)
	}
	start, err := s.RecoverTurn(t.Context(), "1")
	if err != nil || start != (TurnStart{TurnID: "1"}) {
		t.Fatalf("RecoverTurn(1) = %+v, %v; want turn 1", start, err)
	}
	if done := complete(t, s, "1"); done.Err != nil || done.Result.LastMessage != "读完了。" {
		t.Fatalf("turn 1, going on: %+v", done)
	}
	if id, done := runTurn(t, s, "再说一遍"); id != "2" || done.Err != nil {
		t.Fatalf("the next turn: %s, %v", id, done.Err)
	}
	if _, err := s.RecoverTurn(t.Context(), "1"); !errors.Is(err, ErrNotRecoverable) {
		t.Fatalf("RecoverTurn(1) after turn 2: %v, want ErrNotRecoverable", err)
	}

	ps := m.Prompts()
	if len(ps) != 2 || ps[0].AccessProgram != std || ps[1].AccessProgram != blue {
		t.Fatalf("requests asking %q; want 2: turn 1 asking standard, turn 2 blue", programs(m))
	}
	if got := texts(ps[0].Input); len(got) != 2 || got[1] != "把 go.mod 读一遍" {
		t.Errorf("turn 1's request, going on: %q; want the instructions and the user's input, once", got)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"session_meta ",
		"response_item message developer 回答只用一句话。",
		"event_msg task_started 1",
		"turn_context gpt-6-luna",
		"response_item message user 把 go.mod 读一遍",
		"event_msg thread_settings_applied", // resumed (Lesson 39)
		"event_msg task_started 1",
		"turn_context gpt-6-luna",
		"response_item message assistant 读完了。",
		"event_msg task_complete 1",
		"event_msg task_started 2",
		"turn_context gpt-6-luna",
		"response_item message user 再说一遍",
		"response_item message assistant 一句话。",
		"event_msg task_complete 2",
	}
	if got := describeLines(readRollout(t, path)); !slices.Equal(got, want) {
		t.Errorf("file:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRecoverTurnTwice: the turn going on is suspended again, before its
// model answers; resumed once more, it goes on again, still asking for
// the program it started with.
func TestRecoverTurnTwice(t *testing.T) {
	first := accessConfig(modeltest.New(t))
	first.Access.Program = std
	path := suspendIn(t, first, "把 go.mod 读一遍")

	g := gate(modeltest.New(t))
	cfg := accessConfig(modeltest.New(t))
	cfg.Engine.Model = g
	s, _ := resume(t, path, cfg)
	if _, err := s.RecoverTurn(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != "1" {
		t.Fatalf("Suspend = %+v, %v; want turn 1 suspended again", out, err)
	}
	suspended(t, s, "1")

	m := modeltest.New(t, modeltest.Answer("读完了。"))
	s, r := resume(t, path, accessConfig(m))
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })
	if r.Open() != "1" {
		t.Fatalf("Open() = %q, want 1", r.Open())
	}
	if _, err := s.RecoverTurn(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, "1"); done.Err != nil {
		t.Fatal(done.Err)
	}
	ps := m.Prompts()
	if len(ps) != 1 || ps[0].AccessProgram != std {
		t.Fatalf("requests asking %q; want 1, asking standard", programs(m))
	}
	if got := texts(ps[0].Input); len(got) != 2 {
		t.Errorf("the request: %q; want the instructions and the user's input, once", got)
	}
}

// TestRecoverTurnNone: a session that was not resumed has no turn open;
// nor has a file whose last turn ended, or was stopped. Nothing goes on,
// and no request is sent.
func TestRecoverTurnNone(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好。"))
	cfg := config(m)
	cfg.Rollout, _ = lockedRollout(t)
	s := Start(t.Context(), cfg)
	if _, err := s.RecoverTurn(t.Context(), "1"); !errors.Is(err, ErrNotRecoverable) {
		t.Fatalf("RecoverTurn, not resumed: %v, want ErrNotRecoverable", err)
	}
	if _, done := runTurn(t, s, "你好"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	ended := cfg.Rollout.Path()

	g := gate(modeltest.New(t))
	cfg = config(g)
	cfg.Rollout, _ = lockedRollout(t)
	s = Start(t.Context(), cfg)
	if _, err := s.StartTurn(t.Context(), "你好"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{"ended": ended, "stopped": cfg.Rollout.Path()} {
		s, r := resume(t, path, config(m))
		if r.Open() != "" {
			t.Errorf("%s: Open() = %q, want none", name, r.Open())
		}
		if _, err := s.RecoverTurn(t.Context(), "1"); !errors.Is(err, ErrNotRecoverable) {
			t.Errorf("%s: RecoverTurn(1): %v, want ErrNotRecoverable", name, err)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(m.Prompts()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}
