//go:build unix

package session

import (
	"os/exec"
	"syscall"
)

// killGroup starts cmd as the leader of a process group of its own, and
// has the end of its context kill the whole group: the shell, and
// whatever the shell started. Killing the shell alone leaves its children
// running, holding the output pipe. Codex starts a command in a group of
// its own too (setsid, utils/pty/src/process_group.rs), and kills the
// group when the command times out (core/src/exec.rs).
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // -pid: the group
	}
}
