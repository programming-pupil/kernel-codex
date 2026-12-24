//go:build unix

package unifiedexec

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// TestRealSnapshotEnv: a startup file sets what kcodex sets for a command,
// and what the policy sets: the command has kcodex's and the policy's, on
// a pipe and on a terminal. Lesson 54.
func TestRealSnapshotEnv(t *testing.T) {
	bash := shelltest.Need(t, usershell.Bash)
	home := shelltest.Home(t, map[string]string{".bashrc": `export TERM=xterm-kitty PAGER=less GH_PAGER=less LANG=C DEMO_REGION=file DEMO_FILE=file
`})
	env := shellenv.Env{Base: shelltest.Env(t, home, "LANG=zh_CN.UTF-8"),
		Policy: shellenv.Policy{Set: map[string]string{"GH_PAGER": "more", "DEMO_REGION": "policy"}}}
	dir := t.TempDir()
	snapshots := usershell.NewSnapshots(usershell.SnapshotOptions{Shell: bash, Dir: filepath.Join(home, "snapshots"), ID: "s-1", Env: env})
	defer snapshots.Close()
	snapshots.Prepare(dir)
	for deadline := time.Now().Add(20 * time.Second); snapshots.Ready(dir) == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no snapshot")
		}
	}
	for _, tty := range []bool{false, true} {
		out, err := realManager(t).Run(t.Context(), Command{Dir: dir, TTY: tty, Env: env, Shell: bash, Login: true, Snapshot: snapshots.Ready(dir),
			Line: `printf '%s|' "$TERM" "$PAGER" "$GH_PAGER" "$LANG" "$DEMO_REGION" "$DEMO_FILE"`}, DefaultExecYield)
		if err != nil {
			t.Fatal(err)
		}
		if want := "dumb|cat|more|C.UTF-8|policy|file|"; out.text != want {
			t.Errorf("tty %v: got %q, want %q", tty, out.text, want)
		}
	}
}
