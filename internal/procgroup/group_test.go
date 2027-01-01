//go:build darwin || linux

package procgroup

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// waits calls Wait in the end, whatever happens, and kills the group first.
func waits(t *testing.T, cmd *exec.Cmd) {
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	})
}

// TestEndAsks: a process that has something to put away, gets to. Killed, it
// would leave it.
func TestEndAsks(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "index.lock")
	cmd := alone(t, `trap 'rm "`+lock+`"; exit' TERM; : > "`+lock+`"; echo started; i=0; while [ $i -lt 6000 ]; do i=$((i+1)); sleep 0.01; done`)
	waits(t, cmd)
	if err := End(cmd.Process, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("its lock is still there: %v", err)
	}
}

// TestEndTakesAll: the leader has gone long since, one of the others does not
// listen: nobody is left, and the leader's end is still there to be read.
func TestEndTakesAll(t *testing.T) {
	cmd := alone(t, `sleep 30 & (sleep 30; :) & (trap '' TERM; echo started; exec sleep 30) & exit 7`)
	waits(t, cmd)
	if err := Exited(cmd.Process); err != nil {
		t.Fatal(err)
	}
	if n := len(Members(cmd.Process.Pid)); n < 3 {
		t.Errorf("%d run on without the leader, want 3 at least", n)
	}
	if Memory(cmd.Process.Pid) == 0 {
		t.Error("and they take no memory")
	}
	start := time.Now()
	if err := End(cmd.Process, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 50*time.Millisecond {
		t.Errorf("the one that does not listen had %v to do so", took)
	}
	if left := Members(cmd.Process.Pid); left != nil {
		t.Errorf("%d are left", left)
	}
	if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 7 {
		t.Errorf("Wait = %v, want the exit code 7", err)
	}
}

// TestExitedKeepsTheNumber: between Exited and Wait nobody else can have the
// number of the group. After Wait there is no such group, or it is another's.
func TestExitedKeepsTheNumber(t *testing.T) {
	cmd := alone(t, "echo started")
	waits(t, cmd)
	if err := Exited(cmd.Process); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("the number is free already: %v", err)
	}
	if m := Members(pid); m != nil {
		t.Errorf("the dead count as members: %d", m)
	}
	if err := End(cmd.Process, time.Minute); err != nil { // nobody to wait for
		t.Error(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	if err := Exited(cmd.Process); err == nil {
		t.Error("Exited, once it has been waited for, says nothing")
	}
}

// TestEndMissesNoChild is TestKillMissesNoChild for End.
func TestEndMissesNoChild(t *testing.T) {
	for i := range 60 {
		cmd := alone(t, "echo started; sleep 10; echo never")
		time.Sleep(time.Duration(rand.IntN(1500)) * time.Microsecond)
		if err := End(cmd.Process, time.Duration(i%2)*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil {
			t.Fatal("it was not ended")
		}
		if !gone(cmd.Process.Pid) {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			t.Fatal("the command the shell was starting runs on")
		}
	}
}

func TestMembers(t *testing.T) {
	if m := Members(syscall.Getpgrp()); !slices.Contains(m, os.Getpid()) {
		t.Errorf("Members of the group of this test, %d, has no %d", m, os.Getpid())
	}
}

// TestNoGroup: the numbers that mean something else to kill(2) never get
// there. The signal is 0, which asks and does nothing, should they.
func TestNoGroup(t *testing.T) {
	for _, pid := range []int{1, 0, -1, -7} {
		if err := signal(&os.Process{Pid: pid}, 0); err == nil || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ESRCH) {
			t.Errorf("a signal for the group of %d got to the system: %v", pid, err)
		}
	}
}

// TestKillEnded: a command that has ended by itself and is cancelled before anybody has waited
// for it did not fail. On macOS the kill was refused, for there is a group, and nobody in it
// that can be signalled; and Wait had that for the command's error.
func TestKillEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "exit 0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	killed := make(chan error, 1)
	cmd.Cancel = func() error { err := Kill(cmd.Process); killed <- err; return err }
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := Exited(cmd.Process); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-killed; err != nil && !errors.Is(err, os.ErrProcessDone) { // Linux signals the dead: nil
		t.Errorf("Kill = %v", err)
	}
	if err := cmd.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		t.Errorf("Wait = %v", err)
	}
}
