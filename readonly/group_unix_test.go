//go:build !windows

package readonly

import (
	"os/exec"
	"syscall"
)

// inGroup has cmd, when its time is up, stopped with all it started: a shell is killed alone, and what it
// waits for would hold on to what cmd prints into, and the test with it.
func inGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
