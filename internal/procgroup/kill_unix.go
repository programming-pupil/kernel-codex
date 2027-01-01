//go:build unix

// Package procgroup kills a command together with all it started: the
// whole process group.
package procgroup

import (
	"errors"
	"fmt"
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
// for a killed one, nor for one that could not be killed, though it may not
// have been waited for yet.
//
// One SIGKILL to the group is not enough on macOS: a child that one of
// its processes is forking at that moment joins the group once the signal
// has gone round, and runs on. Killing a shell within 1.5 ms of its first
// output missed the command it was starting in 303 of 3283 tries. So Kill
// goes round again, until the group is empty. Codex kills once
// (kill_process_group in utils/pty/src/process_group.rs). Lesson 56.
func Kill(p *os.Process) error {
	err := signal(p, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM) && allDead(p.Pid) {
		return os.ErrProcessDone
	}
	if err != nil {
		return err
	}
	for end := time.Now().Add(killTime); time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		if signal(p, syscall.SIGKILL) != nil {
			break // nobody left to signal
		}
	}
	return nil
}

// signal sends sig to the group p leads. Every signal to a group goes
// through here, for its number goes to kill(2) with a minus before it, and
// some have another meaning there: 0 is the group of whoever calls, 1 made
// -1 is every process it may signal, and -1, which a released os.Process
// has, made 1 is init. Lesson 75.
func signal(p *os.Process, sig syscall.Signal) error {
	if p.Pid <= 1 {
		return fmt.Errorf("no process group is led by %d", p.Pid)
	}
	return syscall.Kill(-p.Pid, sig)
}
