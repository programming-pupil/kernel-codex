//go:build unix

// Package procgroup kills a command together with all it started: the
// whole process group.
package procgroup

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// killTime is how long Kill goes on at most. Somebody is left after it
// only if stuck in the kernel, or dead and not reaped yet.
const killTime = 200 * time.Millisecond

// Kill kills every process in the group p leads. It returns
// os.ErrProcessDone if the group is gone already, as an exec.Cmd wants of
// its Cancel: a command that has just exited by itself is then not taken
// for a killed one.
//
// One SIGKILL to the group is not enough on macOS: a child that one of
// its processes is forking at that moment joins the group once the signal
// has gone round, and runs on. Killing a shell within 1.5 ms of its first
// output missed the command it was starting in 303 of 3283 tries. So Kill
// goes round again, until the group is empty. Codex kills once
// (kill_process_group in utils/pty/src/process_group.rs). Lesson 56.
func Kill(p *os.Process) error {
	err := syscall.Kill(-p.Pid, syscall.SIGKILL) // -pid: the group
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	if err != nil {
		return err
	}
	for end := time.Now().Add(killTime); time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		if syscall.Kill(-p.Pid, syscall.SIGKILL) != nil {
			break // nobody left to signal
		}
	}
	return nil
}
