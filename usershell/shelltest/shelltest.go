// Package shelltest is for tests that run a login or an interactive shell:
// such a shell reads the startup files of whoever runs the test, runs what
// is in them, and may show what they hold. Here it gets a home made for
// the test, and a test that would do without fails before a shell starts.
// Lesson 54.
package shelltest

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/usershell"
)

// Need is the shell of kind k; the test is skipped if it is not there, as
// zsh is not on many a Linux.
func Need(t testing.TB, k usershell.Kind) usershell.Shell {
	t.Helper()
	s := usershell.Shell{}.Named(string(k))
	if s.Kind != k {
		t.Skipf("no %s here", k)
	}
	return s
}

// Home makes a home folder with the startup files given, by name.
func Home(t testing.TB, files map[string]string) string {
	t.Helper()
	home := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// Env is the environment of a program run by somebody whose home is home,
// a folder of Home's: HOME, ZDOTDIR, a PATH, a TERM, and more.
func Env(t testing.TB, home string, more ...string) []string {
	t.Helper()
	env := append([]string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=/usr/bin:/bin", "TERM=xterm-256color"}, more...)
	Guard(t, env)
	return env
}

// Guard ends the test unless a shell started with env keeps to a home of
// the test's: HOME and ZDOTDIR are there, below the folder for temporary
// files, and are not the home of who runs the test. A shell started
// without HOME looks up the real one.
func Guard(t testing.TB, env []string) {
	t.Helper()
	me, err := user.Current()
	if err != nil {
		t.Fatal("shelltest: whose home it must not be, nobody says:", err)
	}
	for _, name := range []string{"HOME", "ZDOTDIR"} {
		dir := ""
		for _, v := range env {
			if s, ok := strings.CutPrefix(v, name+"="); ok {
				dir = s // the last one counts
			}
		}
		in, err := filepath.Rel(os.TempDir(), dir)
		if dir == "" || dir == me.HomeDir || err != nil || strings.HasPrefix(in, "..") {
			t.Fatalf("shelltest: %s is not a folder of the test's: a shell would read somebody's own startup files", name)
		}
	}
}
