package kcodex

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
)

// The index of the sessions keeps up with each session's file, never
// ahead of it. Lesson 42.

// indexed is an Agent that writes its sessions down, with an index of
// them. The model answers with script.
func indexed(t *testing.T, script ...modeltest.Reply) (*Agent, *state.Index) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sessions")
	x, _, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Model: modeltest.New(t, script...), ModelName: "gpt-6-luna", SessionsDir: dir, Index: x})
	if err != nil {
		t.Fatal(err)
	}
	return a, x
}

// rows are the rows of the index, by id.
func rows(t *testing.T, x *state.Index) map[string]state.Row {
	t.Helper()
	rs, err := x.Rows()
	if err != nil {
		t.Fatal(err)
	}
	m := make(map[string]state.Row, len(rs))
	for _, r := range rs {
		m[r.ID] = r
	}
	return m
}

// caughtUp fails t unless the index's row of s has read all of its file.
func caughtUp(t *testing.T, x *state.Index, s *Session, title string) {
	t.Helper()
	r, ok := rows(t, x)[s.ID()]
	if !ok {
		t.Fatalf("no row of session %s", s.ID())
	}
	info, err := os.Stat(s.RolloutPath())
	if err != nil {
		t.Fatal(err)
	}
	if r.Offset != info.Size() || r.RolloutPath != s.RolloutPath() || r.Title != title {
		t.Errorf("row = offset %d, file %s, title %q; want offset %d (the file's size), %s, %q",
			r.Offset, r.RolloutPath, r.Title, info.Size(), s.RolloutPath(), title)
	}
}

// TestIndexFollows: a session's row comes with its file, as its first
// turn starts, and has all of the file once each turn is over, and once
// the session is closed. A session that ran no turn has no file, and no
// row: the index is never ahead of the files.
func TestIndexFollows(t *testing.T) {
	a, x := indexed(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	s := a.Start(t.Context())
	if rs := rows(t, x); len(rs) != 0 {
		t.Fatalf("a session with no turn yet: rows %v, want none", rs)
	}
	seen := false
	_, err := s.Run(t.Context(), "第一个问题", func(Event) {
		if !seen {
			seen = true
			if _, ok := rows(t, x)[s.ID()]; !ok {
				t.Error("the first turn started, its file is there, and no row")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	caughtUp(t, x, s, "第一个问题")
	if _, err := s.Run(t.Context(), "第二个问题", nil); err != nil {
		t.Fatal(err)
	}
	caughtUp(t, x, s, "第一个问题")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	caughtUp(t, x, s, "第一个问题")

	idle := a.Start(t.Context()) // closed before any turn: no file
	if err := idle.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(idle.RolloutPath()); !os.IsNotExist(err) {
		t.Fatalf("a session that ran no turn: its file %v", err)
	}
	if rs := rows(t, x); len(rs) != 1 {
		t.Errorf("rows %v, want only the session with a file", rs)
	}
}

// TestIndexResumed: a session resumed keeps its row up with what it
// writes on.
func TestIndexResumed(t *testing.T) {
	a, x := indexed(t, modeltest.Answer("记住了。"), modeltest.Answer("蓝色。"))
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "我喜欢蓝色，记住。", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Open(s.RolloutPath(), rollout.LockDir(a.sessionsDir))
	if err != nil {
		t.Fatal(err)
	}
	s2, err := a.Resume(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if _, err := s2.Run(t.Context(), "我喜欢什么颜色？", nil); err != nil {
		t.Fatal(err)
	}
	caughtUp(t, x, s2, "我喜欢蓝色，记住。")
}

// TestIndexResumeID: ResumeID finds a session's file by the index, and
// checks it: a file moved is found where it is, the row follows it; a
// file removed is no session, and no row.
func TestIndexResumeID(t *testing.T) {
	a, x := indexed(t, modeltest.Answer("记住了。"), modeltest.Answer("蓝色。"), modeltest.Answer("好。"))
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "我喜欢蓝色，记住。", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(a.sessionsDir, "2020", "01", "01", filepath.Base(s.RolloutPath()))
	if err := os.MkdirAll(filepath.Dir(moved), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.RolloutPath(), moved); err != nil {
		t.Fatal(err)
	}
	s2, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatalf("ResumeID of a file moved: %v", err)
	}
	if _, err := s2.Run(t.Context(), "我喜欢什么颜色？", nil); err != nil {
		t.Fatal(err)
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	if s2.RolloutPath() != moved {
		t.Errorf("the session went on in %s, want %s", s2.RolloutPath(), moved)
	}
	caughtUp(t, x, s2, "我喜欢蓝色，记住。")

	gone := a.Start(t.Context())
	if _, err := gone.Run(t.Context(), "随便问问", nil); err != nil {
		t.Fatal(err)
	}
	if err := gone.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone.RolloutPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResumeID(t.Context(), gone.ID()); !errors.Is(err, ErrNoSession) {
		t.Errorf("ResumeID of a file removed = %v, want ErrNoSession", err)
	}
	if _, ok := rows(t, x)[gone.ID()]; ok {
		t.Errorf("the row of a file removed is still there")
	}
}

// TestIndexFails: an index that cannot be written does not stop a
// session: its turns run, its file is whole. Once it can be written
// again, the next Sync reads what the ones before it could not.
func TestIndexFails(t *testing.T) {
	a, x := indexed(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	home := filepath.Dir(x.Path())
	if err := os.Chmod(home, 0o500); err != nil { // no new file there: the index is not written
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "第一个问题", nil); err != nil {
		t.Fatalf("the index cannot be written, and the turn failed: %v", err)
	}
	if rs := rows(t, x); len(rs) != 0 {
		t.Fatalf("rows %v, want none: the index could not be written", rs)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(t.Context(), "第二个问题", nil); err != nil {
		t.Fatal(err)
	}
	caughtUp(t, x, s, "第一个问题")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestIndexOtherFolder: an index of another folder is refused.
func TestIndexOtherFolder(t *testing.T) {
	x, _, err := state.Open(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = New(Config{Model: modeltest.New(t), ModelName: "gpt-6-luna",
		SessionsDir: filepath.Join(t.TempDir(), "sessions"), Index: x})
	if err == nil || !strings.Contains(err.Error(), "Config.Index") {
		t.Errorf("New = %v, want an error about Config.Index", err)
	}
}
