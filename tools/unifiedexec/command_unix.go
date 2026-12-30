//go:build unix

package unifiedexec

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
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

// inheritedIgnored is what kcodex was started ignoring: a shell script
// has what it starts with & ignore SIGINT, and nohup, SIGHUP. Of these
// two alone, Go keeps it so, and a command would inherit it: neither
// Ctrl-C nor hanging up would stop it. Asked once: signal.Ignored
// forgets it after the first Notify.
var inheritedIgnored = sync.OnceValue(func() []os.Signal {
	var sigs []os.Signal
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGHUP} {
		if signal.Ignored(sig) {
			sigs = append(sigs, sig)
		}
	}
	return sigs
})

// startCommand starts cmd with no signal ignored. A signal kcodex
// handles, and one that Notify takes is, goes back to its default in a
// command it starts; Stop has kcodex ignore it as before. Codex resets
// six signals for a command on a terminal (configure_child_terminal in
// utils/pty/src/pty.rs), SIGPIPE alone for one without. Lesson 51.
func startCommand(cmd *exec.Cmd) error {
	if sigs := inheritedIgnored(); len(sigs) > 0 {
		c := make(chan os.Signal, 1) // nobody reads it: ignored, still
		signal.Notify(c, sigs...)
		defer signal.Stop(c)
	}
	return cmd.Start()
}

// pipeHolds is the most a pipe can hold on Linux, unless root says otherwise
// (/proc/sys/fs/pipe-max-size), and more than one does anywhere else.
const pipeHolds = 1 << 20

// readWhatIsThere reads what out, a pipe or a terminal that does not block, holds
// now, and gives it to write, buf by buf. It does not wait for more. Something may
// write to it faster than it is read here: what was there first comes first, and
// after pipeHolds bytes none of it is left. Lesson 93.
func readWhatIsThere(out *os.File, buf []byte, write func([]byte)) {
	conn, err := out.SyscallConn()
	if err != nil {
		return
	}
	for left := pipeHolds; left > 0; {
		n := 0
		if err := conn.Control(func(fd uintptr) { // out.Read says that the deadline is over, and no more
			for {
				if n, err = syscall.Read(int(fd), buf); !errors.Is(err, syscall.EINTR) {
					return
				}
			}
		}); err != nil || n <= 0 { // EAGAIN: nothing is there now
			return
		}
		write(buf[:n])
		left -= n
	}
}

// groupSignals returns how to interrupt p's group and how to kill it.
// -pid is the group. To interrupt a group that is gone already is no
// error: there is nothing left to stop. Codex: interrupt_process_group and
// kill_process_group (utils/pty/src/process_group.rs).
func groupSignals(p *os.Process) (interrupt, kill func() error) {
	interrupt = func() error {
		if err := syscall.Kill(-p.Pid, syscall.SIGINT); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return nil
	}
	return interrupt, func() error { return procgroup.Kill(p) }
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
