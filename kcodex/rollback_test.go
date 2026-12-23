package kcodex_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 46: Agent.Rollback.

// TestRollbackGoesOn: a session open, rolled back, goes on from the turn
// before those dropped, under its id, with the settings it had and the
// effort its requests pinned: its next request is the one the turn
// dropped sent, all but the user's words, byte for byte.
func TestRollbackGoesOn(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"),
		modeltest.Answer("三。"), modeltest.Answer("改过的三。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "medium")
	s := a.Start(t.Context())
	run(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Effort: kcodex.Value("high")}); err != nil {
		t.Fatal(err)
	}
	run(t, s, "第二轮")
	dropped := run(t, s, "第三轮").TurnID
	r, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r == s || r.ID() != s.ID() || r.RolloutPath() == s.RolloutPath() {
		t.Errorf("rolled back: %s in %s; want the session under its id, opened again, in a new file", r.ID(), r.RolloutPath())
	}
	if got := a.Sessions(); !slices.Equal(got, []string{s.ID()}) {
		t.Errorf("the Agent has %q open, want the session once", got)
	}
	if st := r.Settings(); st.Effort != "high" {
		t.Errorf("rolled back, it runs with effort %q, want the one it had, high", st.Effort)
	}
	if res := run(t, r, "改问第三轮"); res.TurnID != dropped {
		t.Errorf("its next turn is %q, want %q: the number of the turn dropped, the one after those kept", res.TurnID, dropped)
	}
	ps := m.Prompts()
	before, after := ps[2], ps[3]
	if len(after.Input) != len(before.Input) || !prefix(t, after.Input, before.Input[:len(before.Input)-1]) {
		t.Fatalf("the request after the rollback says %q,\nthe one of the turn dropped %q", said(after), said(before))
	}
	if got := said(after)[len(after.Input)-1]; got != "user 改问第三轮" {
		t.Errorf("it ends with %q", got)
	}
	if effort(after) != effort(before) {
		t.Errorf("effort sent at the top level %q, the turn dropped sent %q: the pin kept", effort(after), effort(before))
	}
}

// TestRollbackMidTurn: a session rolled back as a turn of it runs: the
// turn is stopped, and dropped, its words and its stop alike.
func TestRollbackMidTurn(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("不会说完。").Hold(0, g),
		modeltest.Answer("二。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	s := a.Start(t.Context())
	run(t, s, "第一轮")
	done := make(chan error, 1)
	go func() { _, err := s.Run(context.Background(), "第二轮", nil); done <- err }()
	g.Wait(t) // the second turn's request is out
	r, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Before: "2"})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := <-done; err == nil {
		t.Error("the turn running went on to the end")
	}
	run(t, r, "换个问法")
	want := []string{"developer 回答只用一句话。", "user 第一轮", "update low", "assistant 一。", "user 换个问法"}
	if got := said(m.Prompts()[2]); !slices.Equal(got, want) {
		t.Errorf("the request after the rollback says %q,\nwant %q", got, want)
	}
}

// TestRollbackRefused: turns the session does not have are refused before
// it is closed: it stays open, as it was. No session of the id: ErrNoSession.
func TestRollbackRefused(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	a := forkAgent(t, filepath.Join(t.TempDir(), "sessions"), m, "low")
	s := a.Start(t.Context())
	defer s.Close()
	run(t, s, "第一轮")
	for _, c := range []struct {
		p    kcodex.RollbackParams
		want error
	}{
		{kcodex.RollbackParams{Turns: 2}, threadstore.ErrTooFewTurns},
		{kcodex.RollbackParams{Before: "9"}, threadstore.ErrNoTurn},
		{kcodex.RollbackParams{}, threadstore.ErrRollbackBounds},
	} {
		if _, err := a.Rollback(t.Context(), s.ID(), c.p); !errors.Is(err, c.want) {
			t.Errorf("Rollback %+v: %v, want %v", c.p, err, c.want)
		}
	}
	if got, ok := a.Session(s.ID()); !ok || got != s {
		t.Fatal("refused, the session is closed")
	}
	if res := run(t, s, "第二轮"); res.TurnID != "2" {
		t.Errorf("its next turn is %q, want 2", res.TurnID)
	}
	if _, err := a.Rollback(t.Context(), "019b4a2e-0000-7000-8000-000000000009", kcodex.RollbackParams{Turns: 1}); !errors.Is(err, kcodex.ErrNoSession) {
		t.Errorf("Rollback of no session: %v, want ErrNoSession", err)
	}
}

// refusing is a store whose Rollback is refused, as if the session's file
// had changed meanwhile.
type refusing struct{ threadstore.Store }

func (refusing) Rollback(p threadstore.RollbackParams) (*rollout.Saved, error) {
	return nil, threadstore.ErrChanged
}

// TestRollbackStoreRefuses: a rollback the store refuses once the session
// is closed: the session is opened again as it was, and returned, with
// the error.
func TestRollbackStoreRefuses(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6.2-sol", Effort: "low",
		Instructions: "回答只用一句话。", Store: refusing{threadstore.NewMemory(nil)}})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	run(t, s, "第一轮")
	r, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
	if !errors.Is(err, threadstore.ErrChanged) || r == nil {
		t.Fatalf("Rollback = %v, %v; want the session, opened again, and ErrChanged", r, err)
	}
	defer r.Close()
	if res := run(t, r, "第二轮"); res.TurnID != "2" {
		t.Errorf("its next turn is %q, want 2: the first one kept", res.TurnID)
	}
}

// TestRollbackNotOpen: a session not open on the Agent, rolled back, is
// opened as ResumeID opens it, with the Agent's settings.
func TestRollbackNotOpen(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("又一个二。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	s := a.Start(t.Context())
	run(t, s, "第一轮")
	run(t, s, "第二轮")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	b := forkAgent(t, dir, m, "high") // another process
	r, err := b.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if st := r.Settings(); st.Effort != "high" {
		t.Errorf("effort %q, want the Agent's, high", st.Effort)
	}
	want := []string{"developer 回答只用一句话。", "user 第一轮", "update low", "assistant 一。", "user 再问一次", "update high"}
	run(t, r, "再问一次")
	if got := said(m.Prompts()[2]); !slices.Equal(got, want) {
		t.Errorf("the request says %q,\nwant %q", got, want)
	}
}
