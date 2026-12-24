//go:build unix

package userinput

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/programming-pupil/kernel-codex/images"
)

// TestLoadOpensNoPipe: opening a named pipe waits for a writer that never
// comes; Load looks at what it is first.
func TestLoadOpensNoPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Input{File(path)}).Load(images.High); err == nil || !strings.Contains(err.Error(), "is not a file") {
		t.Errorf("Load: %v", err)
	}
}
