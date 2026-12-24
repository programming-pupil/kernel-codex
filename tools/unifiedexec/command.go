package unifiedexec

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// command is one command running in a session, as the Manager sees it:
// what it wrote since it was last read, whether it exited and how, and a
// way to stop it. start makes one of a real process; tests make them of
// goroutines, so that what waits for them runs on a fake clock.
type command struct {
	mu      sync.Mutex
	pending *headTail // what it wrote since it was last read
	code    int       // its exit code, once exited is closed

	exited chan struct{} // closed once it exited
	closed chan struct{} // closed once its output is closed: no more comes

	interrupt func() error // sends SIGINT to it and to what it started
	kill      func() error // SIGKILL, the same way
	// typeIn types s at the command's terminal, by deadline; hangUp closes
	// the terminal. nil for a command without one. Lesson 51.
	typeIn func(ctx context.Context, s string, deadline time.Time) error
	hangUp func()
	// stopReading gives up reading its output, which something it started
	// may hold open long after it exited. May be nil.
	stopReading func()
	stopOnce    sync.Once
}

func newCommand() *command {
	return &command{
		pending: newHeadTail(maxOutputBytes),
		exited:  make(chan struct{}),
		closed:  make(chan struct{}),
	}
}

func (c *command) write(p []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.pending.Write(p) // never fails
}

// take returns what the command wrote since it was last read, and starts
// afresh.
func (c *command) take() *headTail {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.pending
	c.pending = newHeadTail(maxOutputBytes)
	return b
}

// exit records that the command exited, with code.
func (c *command) exit(code int) {
	c.mu.Lock()
	c.code = code
	c.mu.Unlock()
	close(c.exited)
}

func (c *command) hasExited() bool {
	select {
	case <-c.exited:
		return true
	default:
		return false
	}
}

func (c *command) exitCode() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code
}

// killWait is how long stop waits, when it waits, for a command it killed
// to exit. SIGKILL cannot be caught; only a process stuck in the kernel
// takes longer.
const killWait = 2 * time.Second

// hangUpWait is how long stop gives a command whose terminal it closed to
// clean up and exit, before it kills it.
const hangUpWait = 200 * time.Millisecond

// stop stops the command and all it started, and gives up its output. If
// wait, it returns once the command exited, killWait at most; if not, it
// returns at once. Codex kills the whole group too, when it terminates a
// process, and when it drops one (UnifiedExecProcess's Drop).
//
// A command on a terminal is hung up on first, as when a person closes
// the window: the kernel sends it SIGHUP. An interactive shell keeps each
// of its background jobs in a group of its own, which killing the shell's
// group does not reach; on SIGHUP the shell passes it on to them. Then it
// is killed, hung up or not. Codex kills right away, and the jobs of a
// shell run on. Lesson 51.
func (c *command) stop(wait bool) {
	c.stopOnce.Do(func() {
		if c.hangUp != nil {
			c.hangUp()
		}
		grace := c.hangUp != nil && !c.hasExited()
		if !grace {
			_ = c.kill() // fails only if they are all gone already
		}
		finish := func() {
			if grace {
				c.exitsWithin(hangUpWait)
				_ = c.kill()
			}
			c.exitsWithin(killWait)
			if c.stopReading != nil {
				c.stopReading()
			}
		}
		if wait {
			finish()
		} else {
			go finish()
		}
	})
}

// exitsWithin waits for the command to exit, d at most.
func (c *command) exitsWithin(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-c.exited:
	case <-t.C:
	}
}

// shell is the shell a command line runs in. Codex runs it in the user's
// shell, as a login shell (-lc); which shell, and login or not, comes in
// a later lesson. /bin/sh is what the commands the user types run in too.
const shell = "/bin/sh"

// start runs line with shell -c, in dir, as the command of a session.
// stdin is /dev/null: nothing can be written to it, and a command that
// reads it reads the end at once instead of waiting forever. stdout and
// stderr go into one pipe, so they come in the order written (Codex
// writes both into one buffer too). The command runs in a session,
// and a process group, of its own: what it starts can be stopped with
// it, and the terminal kcodex runs on is out of its reach.
func start(line, dir string) (*command, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := shellCommand(line, dir)
	cmd.Stdout, cmd.Stderr = w, w // Stdin nil: /dev/null
	ownSession(cmd)
	err = startCommand(cmd)
	_ = w.Close() // the command has its own copy; ours would keep the pipe open
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	c := follow(cmd, r)
	c.stopReading = func() { _ = r.Close() } // a Read waiting on r returns
	return c, nil
}

// startTTY runs line as start does, but on a terminal of its own: a
// person at a keyboard, as far as the command can tell. What it writes,
// stdout and stderr alike, is what a screen would show, the echo of what
// is typed included. Lesson 51.
func startTTY(line, dir string) (*command, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	cmd := shellCommand(line, dir)
	attach(cmd, slave)
	err = startCommand(cmd)
	_ = slave.Close() // the command has its own; ours would keep the terminal in use
	if err != nil {
		_ = master.Close()
		return nil, err
	}
	c := follow(cmd, master)
	c.typeIn = func(ctx context.Context, s string, deadline time.Time) error {
		return typeIn(ctx, master, s, deadline)
	}
	c.hangUp = func() { _ = master.Close() } // a Read waiting on master returns too
	return c, nil
}

// StartDetached starts cmd as start starts a command of its own: the
// leader of a session of its own, out of reach of the terminal kcodex runs
// on, and with no signal ignored that kcodex was started ignoring. The
// commands the user types start so too (Lesson 52): they are no less a
// command of kcodex's than the model's. Codex starts the user's in a
// session of its own as well (detach_from_tty, core/src/spawn.rs), but
// leaves the signals as they are.
func StartDetached(cmd *exec.Cmd) error {
	ownSession(cmd)
	return startCommand(cmd)
}

// shellCommand is line, to run with shell -c, in dir.
func shellCommand(line, dir string) *exec.Cmd {
	cmd := exec.Command(shell, "-c", line)
	cmd.Dir = dir
	// What exec gives a command when told nothing, the program's own
	// environment, as the commands the user types get it (Lesson 10),
	// with execEnv set over it. kcodex reads none of it itself.
	cmd.Env = commandEnv(cmd.Environ())
	return cmd
}

// follow makes a command of cmd, started, which writes to what out reads.
func follow(cmd *exec.Cmd, out *os.File) *command {
	c := newCommand()
	c.interrupt, c.kill = groupSignals(cmd.Process)
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := out.Read(buf)
			if n > 0 {
				c.write(buf[:n])
			}
			// The end: all that held the pipe, or the terminal, closed it
			// (a terminal then says EIO on Linux); or we closed out.
			if err != nil {
				break
			}
		}
		close(c.closed)
	}()
	go func() {
		_ = cmd.Wait() // not an error to us: how it exited is in ProcessState
		c.exit(exitCode(cmd.ProcessState))
	}()
	return c
}

// execEnv is set for every command, on a terminal or not, over what
// kcodex itself got: no colors and no pager, since the model reads the
// output as text and nobody presses q; UTF-8 text. On a terminal they
// matter most: with a pipe most programs do without both anyway. Codex's
// UNIFIED_EXEC_ENV (core/src/unified_exec/process_manager.rs), but
// CODEX_CI, which kcodex calls KCODEX_CI, as it calls CODEX_HOME
// KCODEX_HOME.
var execEnv = [][2]string{
	{"NO_COLOR", "1"},
	{"TERM", "dumb"},
	{"LANG", "C.UTF-8"},
	{"LC_CTYPE", "C.UTF-8"},
	{"LC_ALL", "C.UTF-8"},
	{"COLORTERM", ""},
	{"PAGER", "cat"},
	{"GIT_PAGER", "cat"},
	{"GH_PAGER", "cat"},
	{"KCODEX_CI", "1"},
}

// commandEnv is base, KEY=value lines, with execEnv set over it. Which of
// the program's variables a command should see at all is a later
// lesson's question, and the program's to answer; here it sees them all,
// as in Codex by default.
func commandEnv(base []string) []string {
	set := map[string]bool{}
	for _, kv := range execEnv {
		set[kv[0]] = true
	}
	env := make([]string, 0, len(base)+len(execEnv))
	for _, line := range base {
		if k, _, _ := strings.Cut(line, "="); !set[k] {
			env = append(env, line)
		}
	}
	for _, kv := range execEnv {
		env = append(env, kv[0]+"="+kv[1])
	}
	return env
}
