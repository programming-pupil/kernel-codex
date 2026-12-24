//go:build unix

package unifiedexec

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// ownSession starts cmd as the leader of a session of its own, and so of
// a process group of its own: the shell, and whatever it starts, unless
// that leaves the group itself. A new session has no controlling
// terminal: what kcodex runs on, the user's, is out of the command's
// reach. With a group alone, as in Lesson 50, a command that asks for a
// password (ssh, sudo) opened /dev/tty, and wrote on the user's screen
// what the model never read. Codex: ProcessMode::NewSession
// (utils/pty/src/pipe.rs). Lesson 51.
func ownSession(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// groupSignals returns how to interrupt p's group and how to kill it.
// -pid is the group. A group that is gone already is no error: there is
// nothing left to stop. Codex: interrupt_process_group and
// kill_process_group (utils/pty/src/process_group.rs).
func groupSignals(p *os.Process) (interrupt, kill func() error) {
	signal := func(sig syscall.Signal) func() error {
		return func() error {
			if err := syscall.Kill(-p.Pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
				return err
			}
			return nil
		}
	}
	return signal(syscall.SIGINT), signal(syscall.SIGKILL)
}

// exitCode is how ps says the command exited: its exit code, or 128 plus
// the signal that killed it, as a shell says it (130 for SIGINT). Codex
// does the same (utils/pty/src/process.rs).
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
