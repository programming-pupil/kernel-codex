package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 10: the second kind of task, a command the user types. It asks
// no model; what it did goes into the history, for the model to read in
// the next turn.

const kindUserShell taskKind = "user_shell"

// userShellTask runs a command the user typed, with /bin/sh -c, and
// records what it did in the history, as a user message in Codex's own
// format. It runs with the user's own rights: no sandbox, no approval.
// Codex's UserShellCommandTask is the same full-access escape hatch
// (PermissionProfile::Disabled, SandboxType::None); its kind is Regular.
//
// timeout is how long the command may run; 0 means userShellTimeout
// (Lesson 52).
type userShellTask struct {
	command string
	timeout time.Duration
}

func (userShellTask) kind() taskKind { return kindUserShell }

// run reports ShellStarted, runs the command, records it, and reports
// ShellDone. A command that fails is no failed turn: its exit code is in
// the history. A command stopped with the turn is recorded as Codex
// records it: exit code -1, "command aborted by user".
func (t userShellTask) run(ctx context.Context, tc *turnContext, _ string) (engine.Result, error) {
	tc.emit(ShellStarted{Command: t.command, Submission: tc.id})
	code, took, out := runShell(ctx, tc.cfg.Cwd, t.command, t.timeout)
	if ctx.Err() != nil {
		code, took, out = -1, 0, "command aborted by user"
	}
	tc.history.Record(codexapi.UserMessage(userShellRecord(t.command, code, took, out)))
	tc.emit(ShellDone{Command: t.command, Submission: tc.id, ExitCode: code, Duration: took, Output: out})
	return engine.Result{}, ctx.Err()
}

// waitDelay is how long Wait waits, once the context has ended or the
// shell has exited, for the output pipe to close: something the command
// started may hold it open long after. Then Wait closes it and returns.
// Codex waits 2 s too (IO_DRAIN_TIMEOUT_MS, core/src/exec.rs), and then
// keeps none of the output; kcodex keeps what it has read.
const waitDelay = 2 * time.Second

// userShellTimeout is how long a command the user types may run, unless
// RunUserShellCommand says otherwise: an hour, as in Codex
// (USER_SHELL_TIMEOUT_MS, core/src/tasks/user_shell.rs). Lesson 52.
const userShellTimeout = time.Hour

// timeoutExitCode is the exit code of a command killed for running out of
// time, as timeout(1) says it: Codex's EXEC_TIMEOUT_EXIT_CODE (core/src/
// exec.rs). Lesson 52.
const timeoutExitCode = 124

// errTimedOut is the cause of a command's context ending for its timeout.
var errTimedOut = errors.New("user shell command timed out")

// runShell runs command with /bin/sh -c, in dir, the working directory of
// the process if "", and says how it exited: its exit code, or -1 if it
// did not exit on its own or never started; how long it took; what it
// wrote, stdout and stderr in one pipe, in the order written, or why it
// never started.
//
// After timeout (userShellTimeout if 0), its whole group is killed, and
// it exited with timeoutExitCode; its output starts with a line that says
// so, Codex's words (build_content_with_timeout, core/src/tools/mod.rs).
// Codex means a user shell command to say it the same way, but never
// does: its timeout comes back as an error, and what the history gets is
// that error, written out as Rust's Debug does, exit code -1. Lesson 52.
//
// Codex runs a user shell command in the cwd of the turn the same way
// (core/src/tasks/user_shell.rs), but reads stdout and stderr apart, and
// puts all of stdout first (aggregate_output, core/src/exec.rs).
//
// The command leads a session of its own, as the model's commands do
// (Lesson 51): what it writes to /dev/tty, asking for a password, fails,
// instead of landing on the user's screen, where neither the history nor
// the model sees it; and it ignores no signal kcodex was started
// ignoring. Lesson 52.
func runShell(ctx context.Context, dir, command string, timeout time.Duration) (exitCode int, took time.Duration, output string) {
	if timeout <= 0 {
		timeout = userShellTimeout
	}
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTimedOut)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Dir = dir
	killGroup(cmd)
	cmd.WaitDelay = waitDelay
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	start := time.Now()
	err := unifiedexec.StartDetached(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	took = time.Since(start)
	var exit *exec.ExitError
	switch {
	case errors.Is(context.Cause(ctx), errTimedOut): // the turn's context, or the session's, did not end first
		return timeoutExitCode, took, fmt.Sprintf("command timed out after %d milliseconds\n%s", took.Milliseconds(), out.String())
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay: the shell exited 0, but something it started
		// still held the output when waitDelay was up.
		return 0, took, out.String()
	case errors.As(err, &exit):
		return exit.ExitCode(), took, out.String()
	default:
		return -1, 0, "execution error: " + err.Error()
	}
}

// userShellRecord is what a user shell command leaves in the history:
// Codex's format, word for word (core/src/context/user_shell_command.rs),
// the markers and the body run together.
func userShellRecord(command string, exitCode int, took time.Duration, output string) string {
	return fmt.Sprintf("<user_shell_command>\n<command>\n%s\n</command>\n<result>\nExit code: %d\nDuration: %.4f seconds\nOutput:\n%s\n</result>\n</user_shell_command>",
		command, exitCode, took.Seconds(), output)
}
