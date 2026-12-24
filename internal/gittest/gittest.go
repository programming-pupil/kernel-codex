// Package gittest runs git for tests: in directories of the test's own,
// with none of the user's config. Lesson 57.
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Try runs git with args in dir and returns what it said, and whether it
// failed. Without a git on the machine the test is skipped.
func Try(t testing.TB, dir string, args ...string) (string, error) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git here")
	}
	cmd := exec.Command(git, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + filepath.Dir(git) + ":/usr/bin:/bin",
		"HOME=" + t.TempDir(), "XDG_CONFIG_HOME=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir), // no repository above the test's
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Run is Try for a git that must not fail.
func Run(t testing.TB, dir string, args ...string) string {
	t.Helper()
	out, err := Try(t, dir, args...)
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return out
}

// Commit makes dir a repository, if it is not one, and commits all that is
// in it.
func Commit(t testing.TB, dir string) {
	t.Helper()
	Run(t, dir, "init", "-q")
	Run(t, dir, "add", "-A")
	Run(t, dir, "commit", "-q", "--allow-empty", "-m", "test")
}
