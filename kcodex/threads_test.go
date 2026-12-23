package kcodex

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// The Agent's table of sessions. Lesson 41.

// TestSessions: the Agent has each session it started, under its id, as
// long as it lasts: closed, or its ctx ended, it is gone.
func TestSessions(t *testing.T) {
	a, err := New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	s1 := a.Start(t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	s2 := a.Start(ctx)
	want := []string{s1.ID(), s2.ID()}
	slices.Sort(want)
	if got := a.Sessions(); !slices.Equal(got, want) {
		t.Errorf("Sessions = %q, want %q", got, want)
	}
	for _, s := range []*Session{s1, s2} {
		if got, ok := a.Session(s.ID()); !ok || got != s {
			t.Errorf("Session(%s) = %p, %v; want %p", s.ID(), got, ok, s)
		}
	}
	if _, ok := a.Session("019b4a2e-0000-7000-8000-000000000041"); ok {
		t.Error("Session of an id no session has: found one")
	}

	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Session(s1.ID()); ok {
		t.Error("closed, and the Agent still has it")
	}
	if got := a.Sessions(); !slices.Equal(got, []string{s2.ID()}) {
		t.Errorf("after one Close: Sessions = %q, want %q", got, []string{s2.ID()})
	}
	cancel()
	waitFor(t, "the end of the session whose ctx ended", s2.s.Done())
	if _, ok := a.Session(s2.ID()); ok {
		t.Error("its ctx ended, and the Agent still has it")
	}
	if got := a.Sessions(); len(got) != 0 {
		t.Errorf("Sessions = %q, want none", got)
	}
}

// TestForgetOnlyItself: a session is closing, and the Agent has not taken
// it out of its table yet, when the same conversation is resumed under
// its id. Taken out late, it must leave the new session in: the Agent
// would lose track of one that runs.
func TestForgetOnlyItself(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	a, err := New(Config{Model: modeltest.New(t, modeltest.Answer("记住了。")), ModelName: "gpt-6-luna",
		SessionsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	s1 := a.Start(t.Context())
	if _, err := s1.Run(t.Context(), "我喜欢蓝色，记住。", nil); err != nil {
		t.Fatal(err)
	}
	held, release := make(chan struct{}), make(chan struct{})
	s1.beforeForget = func() { close(held); <-release }
	closed := make(chan error, 1)
	go func() { closed <- s1.Close() }()
	waitFor(t, "Close, the session over", held)

	saved, err := rollout.Open(s1.RolloutPath(), rollout.LockDir(dir)) // its lock is free
	if err != nil {
		t.Fatal(err)
	}
	s2, err := a.Resume(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	close(release)
	if err := waitFor(t, "Close", closed); err != nil {
		t.Fatal(err)
	}
	if got, ok := a.Session(s2.ID()); !ok || got != s2 {
		t.Errorf("the session resumed while the one before it closed: Session = %p, %v; want %p", got, ok, s2)
	}
	if got := a.Sessions(); !slices.Equal(got, []string{s2.ID()}) {
		t.Errorf("Sessions = %q, want %q", got, []string{s2.ID()})
	}
}
