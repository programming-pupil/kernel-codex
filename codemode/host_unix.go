//go:build unix

package codemode

import (
	"os/exec"
	"syscall"
)

// apart has cmd start in a session of its own, away from the terminal: a
// Ctrl-C there is for kcodex, which then ends its scripts itself. It starts
// in the root directory, so as to hold on to none.
func apart(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Dir = "/"
}
