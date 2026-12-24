//go:build unix

package usershell

import (
	"os/exec"
	"syscall"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// ownGroup starts cmd as the leader of a session, and a process group, of
// its own: the terminal kcodex runs on is out of its reach, and when its
// context ends, all of the group is killed.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return procgroup.Kill(cmd.Process) }
}
