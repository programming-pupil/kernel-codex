package session

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 10: the second kind of task, a command the user types. It asks
// no model; what it did goes into the history, for the model to read in
// the next turn.

const kindUserShell taskKind = "user_shell"

// userShellTask runs a command the user typed, in the user's shell, and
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
	r := runShell(ctx, tc.cfg.Cwd, t, tc.shell, tc.cfg.CommandEnv, tc.sessionID)
	tc.history.Record(r.item(t.command, tc.cfg.model().TruncationPolicy))
	tc.emit(r.done(t.command, tc.id))
	return engine.Result{}, ctx.Err()
}

// shellResult is how a command the user typed went. Lesson 52.
type shellResult struct {
	exitCode int           // -1 if it did not exit on its own, or never started
	took     time.Duration // 0 if it was stopped with its turn, or never started
	notice   string        // what kcodex says of it, before what it wrote
	out      *unifiedexec.Capture
}

// item is the record the history gets: what the command wrote is cut to
// policy, that of the turn's model, as the output of a tool is, and the
// model is told so. Codex: user_shell_command_fragment (core/src/
// user_shell_command.rs).
func (r shellResult) item(command string, policy models.TruncationPolicy) codexapi.Item {
	return codexapi.UserMessage(userShellRecord(command, r.exitCode, r.took, r.out.Cut(r.notice, policy)))
}

// done is the event the client gets, for submission id: the output is not
// cut to the model's policy.
func (r shellResult) done(command, id string) ShellDone {
	return ShellDone{Command: command, Submission: id, ExitCode: r.exitCode, Duration: r.took, Output: r.notice + r.out.String()}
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

// runShell runs t's command, as sh says a command of the user's starts
// (Lesson 54), in dir, the working directory of the process if "", and
// says how it went. What it writes, stdout and
// stderr, goes into one pipe, and is kept in the order written, 1 MiB of
// it at most (unifiedexec.Capture). If ctx ends first, the command is
// killed, and what it wrote is dropped: "command aborted by user", as in
// Codex.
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
//
// Its environment is env's, by the same policy as the model's commands,
// with the session's id, threadID; but not what kcodex sets for those
// (no colors, no pager): it is the user's. Codex does the same. Lesson 53.
func runShell(ctx context.Context, dir string, t userShellTask, sh usershell.Commands, env shellenv.Env, threadID string) shellResult {
	timeout := t.timeout
	if timeout <= 0 {
		timeout = userShellTimeout
	}
	// The clock starts before the timeout does: a command that timed out
	// took timeout at least, not a hair less.
	start := time.Now()
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTimedOut)
	defer cancel()
	out := unifiedexec.NewCapture()
	args := sh.ForUser(t.command, dir)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	env.Set(cmd, shellenv.Command{ThreadID: threadID})
	killGroup(cmd)
	cmd.WaitDelay = waitDelay
	cmd.Stdout = out
	cmd.Stderr = out // the same writer: one pipe
	err := unifiedexec.StartDetached(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	took := time.Since(start)
	var exit *exec.ExitError
	switch {
	case errors.Is(context.Cause(ctx), errTimedOut):
		return shellResult{exitCode: timeoutExitCode, took: took, out: out,
			notice: fmt.Sprintf("command timed out after %d milliseconds\n", took.Milliseconds())}
	case ctx.Err() != nil: // the turn was stopped, or the session
		return shellResult{exitCode: -1, notice: "command aborted by user", out: unifiedexec.NewCapture()}
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay: the shell exited 0, but something it started
		// still held the output when waitDelay was up.
		return shellResult{took: took, out: out}
	case errors.As(err, &exit):
		return shellResult{exitCode: exit.ExitCode(), took: took, out: out}
	default:
		return shellResult{exitCode: -1, notice: "execution error: " + err.Error(), out: out}
	}
}

// userShellRecord is what a user shell command leaves in the history:
// Codex's format, word for word (core/src/context/user_shell_command.rs),
// the markers and the body run together.
func userShellRecord(command string, exitCode int, took time.Duration, output string) string {
	return fmt.Sprintf("<user_shell_command>\n<command>\n%s\n</command>\n<result>\nExit code: %d\nDuration: %.4f seconds\nOutput:\n%s\n</result>\n</user_shell_command>",
		command, exitCode, took.Seconds(), output)
}
