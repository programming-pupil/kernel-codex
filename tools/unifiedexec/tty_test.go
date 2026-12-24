//go:build darwin || linux

package unifiedexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Real commands on real terminals. As in command_unix_test.go, each test
// closes its Manager at the end, which stops whatever is left.

// screen polls session id until what it wrote, added to have, matches
// want, and returns it all.
func screen(t *testing.T, m *Manager, id int, have, want string) string {
	t.Helper()
	re := regexp.MustCompile(want)
	s := m.lookup(id)
	for deadline := time.Now().Add(10 * time.Second); !re.MatchString(have); time.Sleep(10 * time.Millisecond) {
		if s == nil || time.Now().After(deadline) {
			t.Fatalf("the screen says %q, want %q", have, want)
		}
		have += s.cmd.take().text()
	}
	return have
}

func TestRealTTYQuestionAndAnswer(t *testing.T) {
	m := realManager(t)
	line := `printf 'Delete? [y/N] '; read -r a; echo "answer: $a"; [ "$a" = y ]`
	out, err := m.ExecTTY(t.Context(), line, t.TempDir(), minYield)
	if err != nil || out.SessionID == 0 {
		t.Fatalf("got %+v, %v", out, err)
	}
	screen(t, m, out.SessionID, out.text, `^Delete\? \[y/N\] $`)
	out, err = m.Write(t.Context(), out.SessionID, "y\n", 10*time.Second)
	if err != nil || out.ExitCode != 0 || out.SessionID != 0 || out.text != "y\r\nanswer: y\r\n" {
		t.Errorf("after y: %+v, %v", out, err)
	}
	// The same without a terminal: the question is answered by the end of
	// the input, and no one asked the model.
	out, err = m.Exec(t.Context(), line, t.TempDir(), 10*time.Second)
	if err != nil || out.ExitCode != 1 || out.text != "Delete? [y/N] answer: \n" {
		t.Errorf("without a terminal: %+v, %v", out, err)
	}
}

func TestRealTTYEnvAndSize(t *testing.T) {
	m := realManager(t)
	out, err := m.ExecTTY(t.Context(), `stty size; echo "$TERM|$PAGER|$NO_COLOR"; exit 3`, t.TempDir(), 10*time.Second)
	if err != nil || out.ExitCode != 3 || out.text != "24 80\r\ndumb|cat|1\r\n" {
		t.Errorf("got %+v, %v", out, err)
	}
}

func TestRealTTYEndOfInput(t *testing.T) {
	m := realManager(t)
	out, err := m.ExecTTY(t.Context(), "echo ready; wc -l", t.TempDir(), minYield)
	if err != nil {
		t.Fatal(err)
	}
	screen(t, m, out.SessionID, out.text, "ready")
	out, err = m.Write(t.Context(), out.SessionID, "a\nb\n\u0004", 10*time.Second)
	if err != nil || out.SessionID != 0 || !regexp.MustCompile(`\b2\r\n$`).MatchString(out.text) {
		t.Errorf("got %+v, %v", out, err)
	}
}

// interactiveShell starts bash as a person has it, with job control:
// each job gets a process group of its own.
func interactiveShell(t *testing.T, m *Manager) (id int) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	out, err := m.ExecTTY(t.Context(), "PS1='$ ' HISTFILE= exec bash --norc --noprofile -i", t.TempDir(), minYield)
	if err != nil {
		t.Fatal(err)
	}
	screen(t, m, out.SessionID, out.text, `\$ $`)
	return out.SessionID
}

// Ctrl-C on a terminal stops the job in the foreground; the shell it runs
// in stays, and takes the next line.
func TestRealTTYCtrlCStopsTheForegroundJobOnly(t *testing.T) {
	m := realManager(t)
	id := interactiveShell(t, m)
	out, err := m.Write(t.Context(), id, "sh -c 'echo up; exec sleep 30'\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	screen(t, m, id, out.text, `\nup\r\n`)
	out, err = m.Write(t.Context(), id, "\u0003", 0)
	if err != nil || out.SessionID != id {
		t.Fatalf("Ctrl-C: %+v, %v", out, err)
	}
	out, err = m.Write(t.Context(), id, "echo still $((40+2))\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	screen(t, m, id, out.text, "still 42")
}

// A background job of an interactive shell is in a process group of its
// own: it goes because the shell, hung up on, takes it along.
func TestRealTTYTerminateAllStopsTheShellsJobs(t *testing.T) {
	m := realManager(t)
	id := interactiveShell(t, m)
	out, err := m.Write(t.Context(), id, "sleep 30 & echo job=$!=\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	job := regexp.MustCompile(`job=(\d+)=`).FindStringSubmatch(screen(t, m, id, out.text, `job=\d+=`))
	pid := pidIn(t, job[1])
	if !alive(pid) || !groupAlive(pid) {
		t.Fatalf("the job, %d, is not there, or not in a group of its own", pid)
	}
	m.TerminateAll()
	for deadline := time.Now().Add(killWait); alive(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = killGroup(pid)
			t.Fatal("the shell's job still runs after TerminateAll")
		}
	}
}

// A command that does not read: the terminal takes some, and the model
// hears how much. Then the terminal takes nothing more, not even Ctrl-C,
// which still stops the command.
func TestRealTTYFullOfInputStillInterrupts(t *testing.T) {
	m := realManager(t)
	out, err := m.ExecTTY(t.Context(), "sleep 30", t.TempDir(), minYield)
	if err != nil {
		t.Fatal(err)
	}
	id := out.SessionID
	lines := strings.Repeat("0123456789\n", 10_000)
	var not InputNotTakenError
	if _, err = m.Write(t.Context(), id, lines, 0); !errors.As(err, &not) || not.Taken == 0 || not.Taken >= not.Total {
		t.Fatalf("typed at a command that does not read: %v", err)
	}
	// The user stops the turn meanwhile: the call does not wait on.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if out, err = m.Write(ctx, id, lines, maxYield); !errors.Is(err, context.DeadlineExceeded) || out.Wall > 10*time.Second {
		t.Errorf("stopped while it types: %+v, %v", out, err)
	}
	out, err = m.Write(t.Context(), id, "\u0003", 10*time.Second)
	if err != nil || out.SessionID != 0 || out.ExitCode != 130 {
		t.Errorf("Ctrl-C: %+v, %v", out, err)
	}
}

// With nobody on the terminal there is no group to interrupt, and no
// other may get the signal, least of all the test binary's own.
func TestInterruptForegroundWithNobodyThere(t *testing.T) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGINT)
	defer signal.Stop(c)
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	if err := interruptForeground(master); err != nil {
		t.Error(err)
	}
	select {
	case <-c:
		t.Error("the test binary got the signal")
	case <-time.After(100 * time.Millisecond):
	}
}
