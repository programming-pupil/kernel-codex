//go:build unix

package usershell

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
)

// TestParse: only all of what a shell says is taken for a snapshot.
func TestParse(t *testing.T) {
	const whole = "welcome\nMARK\x00opts\x00funcs\x00aliases\x00A=1\x00B=\x00MARK\x00"
	for _, tt := range []struct {
		name, out string
		ok        bool
	}{
		{"whole", whole, true},
		{"cut before the end", strings.TrimSuffix(whole, "MARK\x00"), false},
		{"cut in a value", whole[:len(whole)-7], false},
		{"nothing", "", false},
		{"only what a file printed", "welcome\n", false},
		{"no variables", "MARK\x00opts\x00funcs\x00aliases\x00MARK\x00", false},
	} {
		st, err := parse(bufio.NewReader(strings.NewReader(tt.out)), "MARK")
		if (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.name, err)
		}
		if tt.ok && (st.options != "opts" || st.functions != "funcs" || st.aliases != "aliases" || strings.Join(st.exports, " ") != "A=1 B=") {
			t.Errorf("%s: %+v", tt.name, st)
		}
	}
}

// TestCheck: a file no shell can read back is no snapshot. Its home is
// the test's: bare reads no startup file, but the test does not count on
// it (shelltest cannot be used from in here).
func TestCheck(t *testing.T) {
	home := t.TempDir()
	for _, k := range []Kind{Bash, Zsh} {
		sh := Shell{}.Named(string(k))
		if sh.Kind != k {
			t.Logf("no %s here", k)
			continue
		}
		for text, ok := range map[string]bool{
			"export A='1'\nf() { echo hi; }\n": true,
			"":                                 true,
			"f() { echo hi;\n":                 false, // half a function
			"export A='1\n":                    false, // half a value
			"no-such-command-here\n":           false,
		} {
			path := filepath.Join(home, "file")
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			err := check(t.Context(), sh, path, home, []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=/usr/bin:/bin"})
			if (err == nil) != ok {
				t.Errorf("%s: %q: %v", k, text, err)
			}
		}
	}
}

// TestTimeout: startup files that take too long leave no snapshot, and
// Report says so.
func TestTimeout(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("sleep 60\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sh := Shell{}.Named("bash")
	if sh.Kind != Bash {
		t.Skip("no bash here")
	}
	reported := make(chan error, 1)
	s := NewSnapshots(SnapshotOptions{Shell: sh, Dir: filepath.Join(home, "snapshots"), ID: "s-1", timeout: 300 * time.Millisecond,
		Env:    shellenv.Env{Base: []string{"HOME=" + home, "PATH=/usr/bin:/bin"}},
		Report: func(err error) { reported <- err }})
	defer s.Close()
	s.Prepare(home)
	select {
	case err := <-reported:
		if want := "the startup files of " + sh.Path + " took more than 300ms"; err.Error() != want {
			t.Errorf("reported %q, want %q", err, want)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nothing reported")
	}
	if s.Ready(home) != nil {
		t.Error("a snapshot")
	}
}

// TestRemoveStale: snapshots nobody used for three days go, and nothing
// kcodex does not name.
func TestRemoveStale(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	for name, age := range map[string]time.Duration{
		"a.1.sh": snapshotRetention + time.Hour, "b.1.tmp": snapshotRetention + time.Hour,
		"c.1.sh": snapshotRetention - time.Hour, "d.1.tmp": time.Minute, "notes.txt": 30 * snapshotRetention,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	removeStale(dir, now)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if got := strings.Join(left, " "); got != "c.1.sh d.1.tmp notes.txt" {
		t.Errorf("left %s", got)
	}
	removeStale(filepath.Join(dir, "not there"), now)
}

// TestPrepareMarksInUse: a turn puts off the day the file goes.
func TestPrepareMarksInUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s-1.1.sh")
	old := time.Now().Add(-2 * snapshotRetention)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	s := NewSnapshots(SnapshotOptions{Shell: Shell{Bash, "/bin/bash"}, Dir: filepath.Dir(path), ID: "s-1"})
	defer s.Close()
	s.byDir["/work"] = &Snapshot{path: path}
	s.Prepare("/work")
	removeStale(filepath.Dir(path), time.Now())
	if s.Ready("/work") == nil {
		t.Error("the snapshot of a session in use is gone")
	}
}
