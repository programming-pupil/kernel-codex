package unifiedexec

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// command is one command running in a session, as the Manager sees it:
// what it wrote since it was last read, whether it exited and how, and a
// way to stop it. start makes one of a real process; tests make them of
// goroutines, so that what waits for them runs on a fake clock.
type command struct {
	mu      sync.Mutex
	pending *kept // what it wrote since it was last read
	code    int   // its exit code, once exited is closed

	// log gets all it writes, before pending drops any of it. nil: it is not
	// saved. Lesson 92.
	log *spill.File
	// ends is how many lines it has ended, midLine whether it is in the middle
	// of the next, and read how many it had ended when it was last read.
	ends, read int
	midLine    bool
	wrote      time.Time // when it last wrote anything

	exited chan struct{} // closed once it exited
	closed chan struct{} // closed once its output is closed: no more comes

	interrupt func() error // sends SIGINT to it and to what it started
	kill      func() error // SIGKILL, the same way
	// typeIn types s at the command's terminal, by deadline; hangUp closes
	// the terminal. nil for a command without one. Lesson 51.
	typeIn func(ctx context.Context, s string, deadline time.Time) error
	hangUp func()
	// reply gives the command what its terminal answers it, without waiting. Lesson
	// 94.
	reply func(answer []byte)
	// stopReading gives up reading its output, which something it started
	// may hold open long after it exited. May be nil.
	stopReading func()
	stopOnce    sync.Once
	cage        *Caged // nil: it runs in none. Lesson 120
	// noMore has the reader take what is there of its output already, and close
	// closed then, whoever holds the output open. An error: it cannot, here. nil
	// for a test's. Lesson 93.
	noMore func() error
}

func newCommand() *command {
	return &command{
		pending: newKept(false),
		exited:  make(chan struct{}),
		closed:  make(chan struct{}),
	}
}

// write takes what the command wrote. The file gets it first, and nobody waits
// for a slow disk but the command: whatever is read of it, the file has. Lesson
// 92. It has it as the command wrote it: only then is it washed. Lesson 93.
func (c *command) write(p []byte) {
	_, _ = c.log.Write(p) // never fails
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.pending.Write(p) // never fails
	c.wrote = time.Now()
	if a := c.pending.answers(); len(a) > 0 {
		c.reply(a)
	}
	if len(p) > 0 {
		c.ends += bytes.Count(p, []byte("\n"))
		c.midLine = p[len(p)-1] != '\n'
	}
}

// take returns what the command wrote since it was last read, and starts
// afresh. If it has exited, that is the last there is of it: all it wrote itself
// is among it (readRest).
//
// Its lines are counted as it wrote them, for that is how the file has them; not
// as they look washed (Lesson 93).
func (c *command) take() piece {
	over := c.hasExited()
	if over {
		c.readRest()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pending.take(over)
	p.lines = spill.Part{From: c.read + 1, To: c.ends, More: !over}
	if c.midLine {
		p.lines.To++
	}
	c.read = c.ends
	return p
}

// readRestWait is how long readRest waits at most: for a disk that hangs.
const readRestWait = 10 * time.Second

// readRest is for a command that exited. What it wrote is in the pipe by then, all
// of it, but whoever reads the pipe may be behind: the machine is busy, or a
// megabyte is being washed. readRest waits until they have it. For what the command
// started, and left holding the pipe open, nobody waits here: wait did.
//
// Without it, a call answered postExitWait after the exit with what had been read
// so far, and said that this was all. Codex does (issue 57413). Lesson 93.
func (c *command) readRest() {
	if c.noMore == nil || c.noMore() != nil {
		return
	}
	t := time.NewTimer(readRestWait)
	defer t.Stop()
	select {
	case <-c.closed:
	case <-t.C:
	}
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

// Command is a command line for the Manager to run, and how. Lesson 53.
type Command struct {
	Line string // what the shell runs
	Dir  string // where; "": the program's working directory
	TTY  bool   // on a terminal of its own (Lesson 51)

	// Env is where its environment comes from, ThreadID and CallID what
	// that says of who runs it (shellenv.Command). The zero Env is the
	// program's environment, all of it. Over it goes execEnv, but for what
	// the policy sets.
	Env              shellenv.Env
	ThreadID, CallID string
	// Permissions is the name of the profile it is started under (shellenv.PermissionProfile). Lesson 119.
	Permissions string

	// Cage, if not nil, is what holds it to what may be read and written. Lesson 120.
	Cage *Caged

	// With is put over all of that, each NAME=value: the policy's too. Lesson 112.
	With []string

	// Shell is the shell that runs Line, /bin/sh if zero; Login, as a
	// login shell. Snapshot, if not nil, is what its startup files set up,
	// for it to source instead of reading them. Lesson 54.
	Shell    usershell.Shell
	Login    bool
	Snapshot *usershell.Snapshot

	// Log, if not nil, gets all it writes, for the model to look up what an
	// answer leaves out; the Manager sees to it that it is closed. FromSaved
	// says that there is none because the command reads one. Lesson 92.
	Log       *spill.File
	FromSaved bool

	// Wash has the model read what a person would have seen of its output in
	// the end, and lines that are the same once. Lesson 93.
	Wash bool

	// Screen has the model read, of a program that fills the screen of its
	// terminal, what is on it at the end of a call. Lesson 94.
	Screen bool
}

// start runs c's line in its shell, in its dir, as the command of a session.
// stdin is /dev/null: nothing can be written to it, and a command that
// reads it reads the end at once instead of waiting forever. stdout and
// stderr go into one pipe, so they come in the order written (Codex
// writes both into one buffer too). The command runs in a session,
// and a process group, of its own: what it starts can be stopped with
// it, and the terminal kcodex runs on is out of its reach.
func (c Command) start() (*command, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := c.cmd()
	cmd.Stdout, cmd.Stderr = w, w // Stdin nil: /dev/null
	ownSession(cmd)
	err = startCommand(cmd)
	_ = w.Close() // the command has its own copy; ours would keep the pipe open
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	started := c.follow(cmd, r, nil)
	started.stopReading = func() { _ = r.Close() } // a Read waiting on r returns
	return started, nil
}

// startTTY runs c as start does, but on a terminal of its own: a
// person at a keyboard, as far as the command can tell. What it writes,
// stdout and stderr alike, is what a screen would show, the echo of what
// is typed included. Lesson 51.
func (c Command) startTTY() (*command, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	cmd := c.cmd()
	attach(cmd, slave)
	err = startCommand(cmd)
	_ = slave.Close() // the command has its own; ours would keep the terminal in use
	if err != nil {
		_ = master.Close()
		return nil, err
	}
	started := c.follow(cmd, master, func(answer []byte) { reply(master, answer) })
	started.typeIn = func(ctx context.Context, s string, deadline time.Time) error {
		return typeIn(ctx, master, s, deadline)
	}
	started.hangUp = func() { _ = master.Close() } // a Read waiting on master returns too
	return started, nil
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

// cmd is c's line, to run in its shell (Lesson 54), in its dir, with its
// environment (Lesson 53).
func (c Command) cmd() *exec.Cmd {
	args := c.Shell.Args(c.Line, c.Login)
	if c.Snapshot != nil {
		args = c.Snapshot.Args(c.Shell, c.Line, c.again())
	}
	if c.Cage != nil {
		args = append(slices.Clone(c.Cage.Args), args...)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = c.Dir
	c.Env.Set(cmd, c.labels())
	if len(c.With) > 0 {
		cmd.Env = append(cmd.Environ(), c.With...) // of two, the last one counts
	}
	return cmd
}

// again are the variables of execEnv a command has, to set once more after
// a snapshot, which says what a startup file made of them: export
// PAGER=less, say, for the user, not for the model. What the policy sets
// is not among them, nor in the snapshot. Lesson 54.
func (c Command) again() [][2]string {
	var again [][2]string
	for _, v := range c.execEnv() {
		if _, set := c.Env.Policy.Set[v[0]]; !set {
			again = append(again, v)
		}
	}
	for _, v := range c.With {
		name, value, _ := strings.Cut(v, "=")
		again = append(again, [2]string{name, value})
	}
	return again
}

// Environment is every variable that comes up in making c's environment,
// and what becomes of it. Nothing runs. Lesson 53.
func (c Command) Environment() []shellenv.Var {
	cmd := exec.Command(c.Shell.Args("", false)[0])
	cmd.Dir = c.Dir
	return c.Env.Explain(cmd, c.labels())
}

// labels is c as its environment is to know it.
func (c Command) labels() shellenv.Command {
	l := shellenv.Command{ThreadID: c.ThreadID, ToolCallID: c.CallID, PermissionProfile: c.Permissions, Defaults: c.execEnv()}
	if c.Cage != nil {
		l.Sandbox, l.NoNetwork = c.Cage.Name, c.Cage.NoNetwork
	}
	return l
}

// Caged is how a command is started that the system holds to something, and who says so if that got in its way: it
// comes from package cage. Lesson 120.
type Caged struct {
	// Args stand before the command's own: a program that makes the cage, and then becomes the command.
	Args []string
	// Name and NoNetwork are what the command gets to know of it (shellenv).
	Name      string
	NoNetwork bool
	// Said is what there is to say about text, which the command wrote, for the model; "": nothing. It is asked about
	// each answer. failed: the command is over, and did not end well. nil: there never is.
	Said func(text string, failed bool) string
}

// follow makes a command of cmd, which run is, started, and which writes to what out
// reads. reply gives it what its terminal answers, if it has one.
func (run Command) follow(cmd *exec.Cmd, out *os.File, reply func([]byte)) *command {
	c := newCommand()
	c.reply, c.cage = reply, run.Cage
	if c.log, c.pending = run.Log, newKept(run.Wash); run.TTY && run.Screen {
		c.pending.onScreen()
	}
	c.interrupt, c.kill = groupSignals(cmd.Process)
	c.noMore = func() error { return out.SetReadDeadline(time.Unix(1, 0)) } // long past: a Read waiting on out returns
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := out.Read(buf)
			if n > 0 {
				c.write(buf[:n])
			}
			// The end: all that held the pipe, or the terminal, closed it
			// (a terminal then says EIO on Linux); or we closed out.
			if errors.Is(err, os.ErrDeadlineExceeded) { // noMore
				readWhatIsThere(out, buf, c.write)
			}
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
//
// What the user's policy sets (Policy.Set) stands: who writes LANG there
// means it. Codex sets these over that too, without a word. Lesson 53.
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

// execEnv is what is set for c: execEnv, and in it what terminal it has.
//
// TERM is what kind of terminal it is, and "dumb" one that cannot even go up a
// line: a program that reads it has no way to fill the screen. less warns, and
// shows plain lines; pico, which is what macOS has for nano, ends at once. So
// a command whose screen is kept (Lesson 94) is told that it is an xterm: what
// these programs use of one, vt does. The rest stays: no pager starts that
// nobody asked for, and little is in color. git is, which looks at TERM alone;
// that is washed off (Lesson 93). Without a terminal it stays "dumb", and a git
// commit with no message ends at once, and says so.
func (c Command) execEnv() [][2]string {
	env := slices.Clone(execEnv)
	if c.TTY && c.Screen {
		env[slices.IndexFunc(env, func(v [2]string) bool { return v[0] == "TERM" })][1] = "xterm-256color"
	}
	return env
}
