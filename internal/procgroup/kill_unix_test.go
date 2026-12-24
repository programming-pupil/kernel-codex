//go:build unix

package procgroup

import (
	"bufio"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// alone starts line in a shell, in a process group of its own, and
// returns once the shell has printed a line.
func alone(t *testing.T, line string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", line)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// gone waits for the group to be empty: killed processes stay in it until
// they are reaped.
func gone(pgid int) bool {
	for end := time.Now().Add(2 * time.Second); syscall.Kill(-pgid, 0) == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// TestKillMissesNoChild kills a shell while it starts its next command.
// With a single SIGKILL, on macOS, about one try in ten leaves that
// command running.
func TestKillMissesNoChild(t *testing.T) {
	for range 100 {
		cmd := alone(t, "echo started; sleep 10; echo never")
		time.Sleep(time.Duration(rand.IntN(1500)) * time.Microsecond)
		waited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(waited) }()
		if err := Kill(cmd.Process); err != nil {
			t.Fatal(err)
		}
		<-waited
		if !gone(cmd.Process.Pid) {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			t.Fatal("the command the shell was starting runs on")
		}
	}
}

// TestKillGone: a group that is gone already is reported the way
// exec.Cmd knows.
func TestKillGone(t *testing.T) {
	cmd := alone(t, "echo started")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := Kill(cmd.Process); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("Kill = %v, want os.ErrProcessDone", err)
	}
}
