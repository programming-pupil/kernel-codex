//go:build unix

package usershell_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// TestSnapshotPathFirst: a startup file that sets PATH anew does not lose
// the directory kcodex puts in it; one that adds to it keeps its place in
// front. Lesson 55.
func TestSnapshotPathFirst(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		for text, want := range map[string]string{
			`export PATH=/demo/bin:/usr/bin:/bin`: "/kcodex/bin:/demo/bin:/usr/bin:/bin\n",
			`export PATH="/demo/bin:$PATH"`:       "/demo/bin:",
			"":                                    "", // somewhere: macOS's /etc/profile puts the system's own in front
		} {
			home := shelltest.Home(t, map[string]string{rc[sh.Kind]: text})
			s := &snapshots{sh: sh, home: home, cwd: t.TempDir(), dir: filepath.Join(t.TempDir(), "shell_snapshots"),
				env: shellenv.Env{Base: shelltest.Env(t, home), PathFirst: "/kcodex/bin"}, reported: make(chan error, 9)}
			s.Snapshots = usershell.NewSnapshots(usershell.SnapshotOptions{Shell: sh, Dir: s.dir, ID: "s-1", Env: s.env,
				Report: func(err error) { s.reported <- err }})
			t.Cleanup(s.Close)
			s.Prepare(s.cwd)
			got := s.run(t, s.ready(t).Args(sh, `echo "$PATH"`, nil))
			if !strings.HasPrefix(got, want) || strings.Count(got, "/kcodex/bin") != 1 {
				t.Errorf("%q: PATH starts with %.40q, want %q, and has /kcodex/bin %d times, want once",
					text, got, want, strings.Count(got, "/kcodex/bin"))
			}
		}
	})
}
