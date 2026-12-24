//go:build unix

package unifiedexec

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/models"
)

// Real processes, with /bin/sh. Each test closes its Manager at the end,
// which kills whatever is left and waits for it.

func realManager(t *testing.T) *Manager {
	m := NewManager()
	t.Cleanup(m.Close)
	return m
}

func TestRealCommandOutputInOrderAndExitCode(t *testing.T) {
	m := realManager(t)
	out, err := m.Exec(t.Context(), "echo out; echo err >&2; echo out2; exit 3", t.TempDir(), DefaultExecYield)
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 3 || out.SessionID != 0 || out.text != "out\nerr\nout2\n" {
		t.Errorf("got %+v", out)
	}
	if out.Wall > 5*time.Second {
		t.Errorf("waited %v for a command that exits at once", out.Wall)
	}
}

func TestRealRunsInDirWithStdinClosedAndItsEnv(t *testing.T) {
	m := realManager(t)
	dir := t.TempDir()
	// cat reads /dev/null: it ends at once instead of waiting for input.
	out, err := m.Exec(t.Context(),
		`cat; pwd -P; printf '%s|%s|%s|%s|%s' "$TERM" "$NO_COLOR" "$KCODEX_CI" "$PAGER" "$COLORTERM"`,
		dir, DefaultExecYield)
	if err != nil {
		t.Fatal(err)
	}
	pwd, env, _ := strings.Cut(out.text, "\n")
	if want := realPath(t, dir); pwd != want {
		t.Errorf("ran in %q, want %q", pwd, want)
	}
	if env != "dumb|1|1|cat|" || out.ExitCode != 0 {
		t.Errorf("env %q, exit code %d", env, out.ExitCode)
	}
}

func TestRealCommandThatDoesNotStart(t *testing.T) {
	m := realManager(t)
	if _, err := m.Exec(t.Context(), "true", "/no/such/dir", DefaultExecYield); err == nil {
		t.Error("no error for a directory that does not exist")
	}
}

func TestRealLongCommandRunsOnAndTerminateAllKillsItsGroup(t *testing.T) {
	m := realManager(t)
	// The shell prints its PID, which is the group's ID, and waits on a
	// child.
	out, err := m.Exec(t.Context(), "echo $$; sleep 30; echo never", t.TempDir(), 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if out.SessionID != firstSessionID {
		t.Fatalf("got %+v, want it still running", out)
	}
	pgid := pidIn(t, out.text)
	if !groupAlive(pgid) {
		t.Fatal("the group is not there")
	}
	m.TerminateAll()
	// The shell is gone by now. Its sleep was killed with it, but is in the
	// group until init has reaped it: on Linux, a moment later.
	for deadline := time.Now().Add(killWait); groupAlive(pgid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell or its sleep still runs after TerminateAll")
		}
	}
	if l := m.List(); len(l) != 0 {
		t.Errorf("List = %v", l)
	}
}

func TestRealInterrupt(t *testing.T) {
	m := realManager(t)
	out, err := m.Exec(t.Context(), "sleep 30", t.TempDir(), 300*time.Millisecond)
	if err != nil || out.SessionID == 0 {
		t.Fatalf("got %+v, %v", out, err)
	}
	if _, err := m.Write(t.Context(), out.SessionID, "q", 0); !errors.Is(err, ErrStdinClosed) {
		t.Errorf("writing q: %v", err)
	}
	out, err = m.Write(t.Context(), out.SessionID, "\u0003", 5*time.Second)
	if err != nil || out.SessionID != 0 || out.ExitCode != 130 { // 128 + SIGINT
		t.Errorf("after Ctrl-C: %+v, %v", out, err)
	}
}

// A command that leaves something running, which holds the output pipe
// open: the answer comes once the shell exits, 50 ms later at most, and
// what it left is killed with its group.
func TestRealBackgroundChildDoesNotHoldTheAnswer(t *testing.T) {
	m := realManager(t)
	out, err := m.Exec(t.Context(), "sleep 30 & echo $!", t.TempDir(), DefaultExecYield)
	if err != nil {
		t.Fatal(err)
	}
	if out.SessionID != 0 || out.ExitCode != 0 || out.Wall > 5*time.Second {
		t.Fatalf("got %+v, want exited, at once", out)
	}
	pid := pidIn(t, out.text)
	deadline := time.Now().Add(killWait)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatal("the sleep it left still runs")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A command that writes 3 MB: 1 MiB is kept, half from the start, half
// from the end, and the model reads 10000 tokens of that.
func TestRealBigOutput(t *testing.T) {
	m := realManager(t)
	out, err := m.Exec(t.Context(), "head -c 3000000 /dev/zero | tr '\\000' a; echo; echo end", t.TempDir(), DefaultExecYield)
	if err != nil {
		t.Fatal(err)
	}
	if out.omitted != 3_000_005-maxOutputBytes || out.OriginalTokens != 750_002 {
		t.Errorf("omitted %d, tokens %d", out.omitted, out.OriginalTokens)
	}
	text := out.Text(DefaultMaxOutputTokens, models.TruncationPolicy{Mode: models.Tokens, Limit: 10_000})
	if !strings.Contains(text, "Original token count: 750002\nOutput:\nWarning: truncated output (original token count: 750002)\n... ") ||
		!strings.HasSuffix(text, "a\nend\n") || len(text) > 41_000 {
		t.Errorf("%d bytes:\n%.300s\n…\n%s", len(text), text, text[len(text)-100:])
	}
}

func pidIn(t *testing.T, s string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		t.Fatalf("no PID in %q", s)
	}
	return pid
}

// realPath is dir with its links resolved, as pwd -P says it: a temp dir
// may be under a link (/var on macOS).
func realPath(t *testing.T, dir string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func alive(pid int) bool       { return syscall.Kill(pid, 0) == nil }
func groupAlive(pgid int) bool { return syscall.Kill(-pgid, 0) == nil }
