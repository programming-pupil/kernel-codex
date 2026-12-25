//go:build darwin || linux

package pluginhost

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/lines"
	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// A Host ends its plugins, as long as it can: not if somebody kills kcodex
// with -9, or closes the window it runs in, or presses Ctrl-C twice, or it
// panics. A plugin that keeps the rules sees its stdin end then, and leaves.
// For the others there is one more process, the keeper, that has nothing to
// do but to outlive kcodex: it is told which groups there are, over a pipe,
// and when the pipe ends without having been told that they are gone, it ends
// them. No signal handler can do that, for there is none for SIGKILL.
//
// Linux can have a child killed when its parent dies (PR_SET_PDEATHSIG;
// Codex sets it for the commands it runs there, utils/pty/src/child_command.rs).
// macOS has nothing like it, and on Linux it is for the child alone, not for
// what that has started.

// keeperArg is what a program is started with that is to be a keeper. ps
// shows it.
const keeperArg = "kcodex-plugin-keeper"

// servesKeeper says that this program calls ServeKeeper.
var servesKeeper atomic.Bool

// ServeKeeper is what a program that has a Host calls first thing in main. If
// the program was started to be a keeper, it is one, and returns true when
// that is over: main is to return then. Else it returns false. Without the
// call no plugin is started.
func ServeKeeper(args []string, in io.Reader) bool {
	if len(args) != 2 || args[1] != keeperArg {
		servesKeeper.Store(true)
		return false
	}
	// "killall kcodex" is for the other one. When that is gone, so is this.
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	keep(in, DefaultLimits.Grace)
	return true
}

// keep reads which groups there are, "+123" and "-123" a line, until in ends,
// and ends those that are left.
func keep(in io.Reader, grace time.Duration) {
	groups := map[int]bool{}
	for r := lines.NewReader(in, 64); ; {
		line, err := r.Next()
		if err != nil {
			break
		}
		s := strings.TrimSpace(string(line))
		if pid, err := strconv.Atoi(strings.TrimLeft(s, "+-")); err == nil && pid > 1 {
			if groups[pid] = true; s[0] == '-' {
				delete(groups, pid)
			}
		}
	}
	var wg sync.WaitGroup
	for pid := range groups {
		wg.Go(func() {
			// Its stdin has ended too: it may be about to leave.
			for end := time.Now().Add(grace); time.Now().Before(end) && len(procgroup.Members(pid)) > 0; {
				time.Sleep(5 * time.Millisecond)
			}
			_ = procgroup.End(&os.Process{Pid: pid}, grace)
		})
	}
	wg.Wait()
}

// keeper is the keeper of a Host, seen from there. It is started with the
// first plugin.
type keeper struct {
	mu     sync.Mutex
	in     io.WriteCloser
	groups map[int]bool
}

// watch has the keeper end the group pid if this process does not. A keeper
// that is gone, whatever became of it, is replaced.
func (k *keeper) watch(pid int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.groups == nil {
		k.groups = map[int]bool{}
	}
	k.groups[pid] = true
	if k.in != nil {
		if _, err := fmt.Fprintf(k.in, "+%d\n", pid); err == nil {
			return nil
		}
		_ = k.in.Close()
	}
	return k.start()
}

func (k *keeper) start() error {
	if !servesKeeper.Load() {
		return errors.New("this program does not call pluginhost.ServeKeeper")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, keeperArg)
	cmd.Env = environment(cmd.Environ())
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if k.in, err = cmd.StdinPipe(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		k.in = nil
		return err
	}
	go func() { _ = cmd.Wait() }()
	for pid := range k.groups {
		if _, err := fmt.Fprintf(k.in, "+%d\n", pid); err != nil {
			return err
		}
	}
	return nil
}

// forget is for a group that is gone. It comes before the number may be given
// to another, that is, before the leader is waited for.
func (k *keeper) forget(pid int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.groups, pid)
	if k.in != nil {
		_, _ = fmt.Fprintf(k.in, "-%d\n", pid) // a keeper that is gone does nothing either
	}
}

// close lets the keeper go. It has nothing left to do.
func (k *keeper) close() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.in != nil {
		_ = k.in.Close()
		k.in = nil
	}
}
