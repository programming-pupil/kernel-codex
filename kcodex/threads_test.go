package kcodex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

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

// written is an Agent that writes its sessions down in a folder of its
// own, which has one of them written: a turn, then closed. The model
// answers that turn, then with script. It returns the Agent and the
// session's id.
func written(t *testing.T, script ...modeltest.Reply) (*Agent, string) {
	t.Helper()
	script = append([]modeltest.Reply{modeltest.Answer("记住了。")}, script...)
	a, err := New(Config{Model: modeltest.New(t, script...), ModelName: "gpt-6-luna",
		SessionsDir: filepath.Join(t.TempDir(), "sessions")})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "我喜欢蓝色，记住。", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return a, s.ID()
}

// TestResumeIDTwice: the session resumed a second time is the one open:
// no second session, no "already has an active writer". Its turns go on
// in one file, numbered on.
func TestResumeIDTwice(t *testing.T) {
	a, id := written(t, modeltest.Answer("蓝色。"), modeltest.Answer("还是蓝色。"))
	s1, err := a.ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s1.Close() }()
	s2, err := a.ResumeID(t.Context(), id)
	if err != nil {
		t.Fatalf("ResumeID of a session open: %v", err)
	}
	if s2 != s1 {
		t.Fatalf("ResumeID twice: two sessions, %p and %p", s1, s2)
	}
	if got, ok := a.Session(id); !ok || got != s1 {
		t.Errorf("Session = %p, %v; want %p", got, ok, s1)
	}
	for i, s := range []*Session{s1, s2} {
		res, err := s.Run(t.Context(), "我喜欢什么颜色？", nil)
		if err != nil || res.TurnID != []string{"2", "3"}[i] {
			t.Errorf("turn %q, %v; want turn %d", res.TurnID, err, i+2)
		}
	}
	if _, err := rollout.Open(s1.RolloutPath(), rollout.LockDir(a.sessionsDir)); !errors.Is(err, rollout.ErrLocked) {
		t.Errorf("Open while it is open: %v, want ErrLocked", err)
	}
}

// TestResumeIDNone: no file of the session, no session.
func TestResumeIDNone(t *testing.T) {
	a, _ := written(t)
	if _, err := a.ResumeID(t.Context(), "019b4a2e-0000-7000-8000-000000000041"); !errors.Is(err, ErrNoSession) {
		t.Errorf("ResumeID of a session never written: %v, want ErrNoSession", err)
	}
	if _, err := a.ResumeID(t.Context(), "../../etc"); err == nil {
		t.Error("ResumeID of no session id: no error")
	}
	if got := a.Sessions(); len(got) != 0 {
		t.Errorf("Sessions = %q after the failures, want none", got)
	}
	b, err := New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ResumeID(t.Context(), "019b4a2e-0000-7000-8000-000000000041"); err == nil {
		t.Error("ResumeID without SessionsDir: no error")
	}
}

// TestResumeOpen: Resume, given the file of a session open, read with no
// lock, returns the session open; given another file of the same session,
// an error.
func TestResumeOpen(t *testing.T) {
	a, id := written(t)
	s, err := a.ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	saved, err := rollout.Load(s.RolloutPath())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.Resume(t.Context(), saved); err != nil || got != s {
		t.Errorf("Resume of the session open = %p, %v; want %p", got, err, s)
	}

	rel, err := filepath.Rel(a.sessionsDir, s.RolloutPath())
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), rel) // a copy, in another folder
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(s.RolloutPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, b, 0o600); err != nil {
		t.Fatal(err)
	}
	copied, err := rollout.Load(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Resume(t.Context(), copied); err == nil || !strings.Contains(err.Error(), "open already") {
		t.Errorf("Resume from a copy of the file of a session open: %v", err)
	}
}

type resumed struct {
	s   *Session
	err error
}

// TestResumeIDAtOnce: two ResumeID of one session, at once. The first
// holds the id while it reads the file; the second waits for it, instead
// of reading the file too, and of finding its lock taken. Both get the one
// session.
func TestResumeIDAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, id := written(t)
		arrived, release := make(chan string, 2), make(chan struct{})
		a.beforeLoad = func(id string) { arrived <- id; <-release }
		ready, got := make(chan struct{}), make(chan resumed, 2)
		for range 2 {
			go func() {
				<-ready // the two set off together
				s, err := a.ResumeID(t.Context(), id)
				got <- resumed{s, err}
			}()
		}
		close(ready)
		synctest.Wait()
		if n := len(arrived); n != 1 {
			t.Errorf("%d went to read the file, want 1: the other waits for it", n)
		}
		close(release)
		var open []*Session
		for range 2 {
			if r := <-got; r.err != nil {
				t.Errorf("ResumeID: %v", r.err)
			} else {
				open = append(open, r.s)
			}
		}
		if len(open) == 2 && open[0] != open[1] {
			t.Errorf("two sessions of one conversation: %p and %p", open[0], open[1])
		}
		for _, s := range open {
			_ = s.Close() // the same one twice is fine
		}
	})
}

// TestResumeIDClosing: ResumeID while the session is closing does not
// hand back the session that is closing: it lets it close, then opens it
// anew.
func TestResumeIDClosing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, id := written(t)
		s1, err := a.ResumeID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		held, release := make(chan struct{}), make(chan struct{})
		s1.beforeShutdown = func() { close(held); <-release }
		closed := make(chan error, 1)
		go func() { closed <- s1.Close() }()
		<-held
		got := make(chan resumed, 1)
		go func() {
			s, err := a.ResumeID(t.Context(), id)
			got <- resumed{s, err}
		}()
		synctest.Wait()
		if len(got) != 0 {
			t.Error("ResumeID did not wait for the session closing")
		}
		close(release)
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		r := <-got
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.s == s1 {
			t.Fatal("ResumeID handed back the session that was closing")
		}
		defer func() { _ = r.s.Close() }()
		if r.s.over() {
			t.Error("ResumeID while it closed: a session over")
		}
		if s, ok := a.Session(id); !ok || s != r.s {
			t.Errorf("Session = %p, %v; want %p", s, ok, r.s)
		}
	})
}
