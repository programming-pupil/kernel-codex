package unifiedexec

import (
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

// stop kills the command and all it started, and gives up its output. If
// wait, it returns once the command exited, killWait at most; if not, it
// returns at once. Codex kills the whole group too, when it terminates a
// process, and when it drops one (UnifiedExecProcess's Drop).
func (c *command) stop(wait bool) {
	c.stopOnce.Do(func() {
		_ = c.kill() // fails only if they are all gone already
		finish := func() {
			t := time.NewTimer(killWait)
			defer t.Stop()
			select {
			case <-c.exited:
			case <-t.C:
			}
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
	cmd := exec.Command(shell, "-c", line)
	cmd.Dir = dir
	// What exec gives a command when told nothing, the program's own
	// environment, as the commands the user types get it (Lesson 10),
	// with execEnv set over it. kcodex reads none of it itself.
	cmd.Env = commandEnv(cmd.Environ())
	cmd.Stdout, cmd.Stderr = w, w // Stdin nil: /dev/null
	ownSession(cmd)
	err = cmd.Start()
	_ = w.Close() // the command has its own copy; ours would keep the pipe open
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	c := newCommand()
	c.interrupt, c.kill = groupSignals(cmd.Process)
	c.stopReading = func() { _ = r.Close() } // a Read waiting on r returns
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				c.write(buf[:n])
			}
			if err != nil { // the end: all that held the pipe closed it, or stopReading
				break
			}
		}
		close(c.closed)
	}()
	go func() {
		_ = cmd.Wait() // not an error to us: how it exited is in ProcessState
		c.exit(exitCode(cmd.ProcessState))
	}()
	return c, nil
}

// execEnv is set for every command, over what kcodex itself got: no
// colors and no pager, since the model reads the output as text and
// nobody presses q; UTF-8 text. Codex's UNIFIED_EXEC_ENV
// (core/src/unified_exec/process_manager.rs), but CODEX_CI, which kcodex
// calls KCODEX_CI, as it calls CODEX_HOME KCODEX_HOME.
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
