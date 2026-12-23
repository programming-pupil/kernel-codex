package threadstore_test

import (
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// TestLocal: the files of a sessions folder are a Store.
func TestLocal(t *testing.T) {
	storetest.Run(t, func(t *testing.T) threadstore.Store {
		s, err := threadstore.NewLocal(filepath.Join(t.TempDir(), "sessions"), threadstore.LocalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

// TestLocalIndexed: with the index of the sessions too (Lesson 42).
func TestLocalIndexed(t *testing.T) {
	storetest.Run(t, func(t *testing.T) threadstore.Store {
		dir := filepath.Join(t.TempDir(), "sessions")
		x, _, err := state.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		s, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: x})
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

// TestMemory: the memory of the process is a Store too, by the same
// tests.
func TestMemory(t *testing.T) {
	storetest.Run(t, func(t *testing.T) threadstore.Store { return threadstore.NewMemory(nil) })
}
