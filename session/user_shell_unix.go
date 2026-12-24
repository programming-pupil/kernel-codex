//go:build unix

package session

import (
	"os/exec"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// killGroup has the end of cmd's context kill its whole process group:
// the shell, and whatever the shell started. Killing the shell alone
// leaves its children running, holding the output pipe. The group is the
// session unifiedexec.StartDetached starts the command in (Lesson 52;
// up to Lesson 51, a group of its own, Setpgid). Codex kills the group
// when the command times out (core/src/exec.rs).
func killGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return procgroup.Kill(cmd.Process) }
}
