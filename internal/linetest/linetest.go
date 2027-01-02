// Package linetest runs lines that a test made up in a shell. A test that makes commands up and runs those nobody
// would be asked about comes by programs that do not end, sooner or later, and is not to wait with them.
// Lesson 118.
package linetest

import (
	"context"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// limit is how long a line may take.
const limit = 30 * time.Second

// Run runs line in the shell sh, in dir, and is what it prints, and whether it came to an end: in time, and by
// itself. If not, it is stopped with all it started.
func Run(sh, line, dir string, env []string) (out []byte, ended bool) {
	out, _, ended = run(limit, nil, sh, line, dir, env)
	return out, ended
}

// Behind is Run with before in front of the shell, what has it run in a cage, say (Lesson 120); and says how it came to
// its end: "exit status 1".
func Behind(before []string, sh, line, dir string, env []string) (out []byte, how string, ended bool) {
	return run(limit, before, sh, line, dir, env)
}

func run(limit time.Duration, before []string, sh, line, dir string, env []string) (out []byte, how string, ended bool) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	args := append(slices.Clone(before), sh, "-c", line)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, env
	cmd.WaitDelay = 5 * time.Second // for one that made a group of its own, and holds on to what cmd prints into
	inGroup(cmd)
	out, _ = cmd.CombinedOutput()
	return out, cmd.ProcessState.String(), ctx.Err() == nil
}

// MostEnd says which of the lines that were made up did not end. To hang harms nobody: it is stopped like any
// command, and some programs do, as comm - - of Ubuntu 26.04 (uutils/coreutils issue 14219). But if it is more
// than one or two, it is not the programs.
func MostEnd(t testing.TB, hung []string) {
	t.Helper()
	for _, line := range hung {
		t.Logf("does not end: %s", line)
	}
	if len(hung) > 2 {
		t.Errorf("%d do not end", len(hung))
	}
}
