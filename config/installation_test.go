package config

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
)

// TestInstallationID: the first call makes the id, a UUID, and writes it
// to the home's installation_id, 0644; the next ones read it. A file with
// no UUID in it gets a new one; one with a UUID and a newline keeps it.
// Lesson 30.
func TestInstallationID(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home") // not made yet
	id, err := InstallationID(home)
	if err != nil || !ids.Valid(id) {
		t.Fatalf("got %q, %v", id, err)
	}
	path := filepath.Join(home, InstallationIDFile)
	b, err := os.ReadFile(path)
	if err != nil || string(b) != id {
		t.Fatalf("the file holds %q (%v), want %q", b, err, id)
	}
	if fi, err := os.Stat(path); runtime.GOOS != "windows" && (err != nil || fi.Mode().Perm() != 0o644) {
		t.Errorf("mode %v (%v), want 0644", fi.Mode().Perm(), err)
	}
	if again, err := InstallationID(home); again != id || err != nil {
		t.Errorf("again: %q, %v; want %q", again, err, id)
	}

	for text, keep := range map[string]bool{
		"not an id\n":                            false,
		"":                                       false,
		"0193A1B2-C3D4-7E5F-8A6B-1C2D3E4F5A6B\n": true,
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := InstallationID(home)
		if err != nil || !ids.Valid(got) {
			t.Fatalf("%q: got %q, %v", text, got, err)
		}
		if keep != (got == "0193a1b2-c3d4-7e5f-8a6b-1c2d3e4f5a6b") {
			t.Errorf("%q: got %q", text, got)
		}
	}
}

// TestInstallationIDAtOnce: kcodex started twenty times at once, the
// file not there yet: all get the same id. Without the locks, each could
// write one of its own. They start together, at a line, round after
// round: one round alone may pass by luck.
func TestInstallationIDAtOnce(t *testing.T) {
	for round := range 20 {
		home := t.TempDir()
		got := make([]string, 20)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() {
				<-start
				id, err := InstallationID(home)
				if err != nil {
					t.Error(err)
				}
				got[i] = id
			})
		}
		close(start)
		wg.Wait()
		for _, id := range got {
			if id != got[0] || !ids.Valid(id) {
				t.Fatalf("round %d: got %q", round+1, got)
			}
		}
	}
}
