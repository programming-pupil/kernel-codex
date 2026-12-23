package kcodex_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestSessionHoldsWriterLock: a session that writes its file holds its
// writer lock until Close: opening the file to resume it, as another
// process would, is refused while it runs, and goes once it is closed.
// Lesson 39.
func TestSessionHoldsWriterLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{SessionsDir: dir}}, modeltest.Answer("好。"))
	if _, err := h.Run("你好"); err != nil {
		t.Fatal(err)
	}
	path, locks := h.Session.RolloutPath(), rollout.LockDir(dir)
	if _, err := rollout.Open(path, locks); !errors.Is(err, rollout.ErrLocked) {
		t.Fatalf("Open while the session runs: %v, want ErrLocked", err)
	}
	if err := h.Session.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := rollout.Open(path, locks)
	if err != nil {
		t.Fatalf("Open once the session is closed: %v", err)
	}
	s.Release()
}
