//go:build unix

package session

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestShutdownKillsGrandchildren: the command's shell starts a sleep of
// its own, and waits for it. Closing the session stops the command at
// once, and kills the sleep too: the shell's whole process group. Killing
// the shell alone would leave the sleep running, holding the output pipe:
// Wait would wait waitDelay for it.
func TestShutdownKillsGrandchildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	shell(t, s, "sleep 30 & echo $! > "+pidFile+"; wait")
	var pid int
	for deadline := time.Now().Add(time.Second); pid == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell did not start its sleep")
		}
		b, _ := os.ReadFile(pidFile) // empty until the shell has written it
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	start := time.Now()
	stopped := make(chan error, 1)
	go func() { stopped <- s.ShutdownAndWait(t.Context()) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(waitDelay + time.Second):
		t.Fatalf("ShutdownAndWait: still waiting after %v", waitDelay+time.Second)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("ShutdownAndWait took %v: it waited for the pipe", took.Round(time.Millisecond))
	}
	// Killed, the sleep may linger a moment, until its new parent reaps it.
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return // no such process: it is gone
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shell's sleep, pid %d, is still there", pid)
		}
	}
}
