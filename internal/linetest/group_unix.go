//go:build unix

package linetest

import (
	"os/exec"
	"syscall"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// inGroup has cmd, when its time is up, stopped with all it started: a shell is killed alone, and what it waits for
// would hold on to what cmd prints into, and the test with it.
func inGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return procgroup.Kill(cmd.Process) }
}
