//go:build unix

package linetest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var env = []string{"PATH=/usr/bin:/bin"}

// TestRunStopsAll: the shell waits for another, which has what the line prints into open. To stop the shell alone is
// to wait on.
func TestRunStopsAll(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	out, _, ended := run(time.Second, nil, "/bin/sh", "echo started; (sleep 3; echo > late) | cat; echo done", dir, env)
	if took := time.Since(start); ended || string(out) != "started\n" || took > 4*time.Second {
		t.Errorf("ended: %v, in %v: %q", ended, took, out)
	}
	time.Sleep(time.Until(start.Add(3500 * time.Millisecond)))
	if _, err := os.Stat(filepath.Join(dir, "late")); err == nil {
		t.Error("what it started ran on")
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	if out, ended := Run("/bin/sh", "echo a > b; cat b no; exit 3", dir, env); !ended || !strings.HasPrefix(string(out), "a\n") || !strings.Contains(string(out), "no") {
		t.Errorf("ended: %v: %q", ended, out)
	}
	if out, how, ended := Behind([]string{"/usr/bin/env", "A=b"}, "/bin/sh", "echo $A; exit 3", dir, env); !ended || string(out) != "b\n" || how != "exit status 3" {
		t.Errorf("behind another: %v, %s: %q", ended, how, out)
	}
}

// said is a test that only remembers.
type said struct {
	testing.TB
	logs, errors int
}

func (*said) Helper()                 {}
func (s *said) Logf(string, ...any)   { s.logs++ }
func (s *said) Errorf(string, ...any) { s.errors++ }

func TestMostEnd(t *testing.T) {
	for n, errors := range []int{0, 0, 0, 1} {
		var s said
		if MostEnd(&s, make([]string, n)); s.logs != n || s.errors != errors {
			t.Errorf("%d: %+v", n, s)
		}
	}
}
