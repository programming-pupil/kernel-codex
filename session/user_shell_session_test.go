//go:build darwin || linux

package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 52: a command the user types leads a session of its own, as the
// model's do since Lesson 51.

// TestUserShellLeadsItsOwnSession: the command's shell is the leader of a
// session of its own, and so of a group of its own, which Shutdown kills.
func TestUserShellLeadsItsOwnSession(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	shell(t, s, "echo $$ > "+pidFile+"; exec sleep 30")
	var pid int
	for deadline := time.Now().Add(2 * time.Second); pid == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell did not write its PID")
		}
		b, _ := os.ReadFile(pidFile) // empty until the shell has written it
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	sid, _, errno := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0)
	if errno != 0 || int(sid) != pid {
		t.Errorf("the command, %d, is in session %d (%v), want its own", pid, sid, errno)
	}
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
}

// TestUserShellCannotReachOurTerminal runs this test binary on a terminal,
// as a user runs kcodex, and has the user type a command that writes to
// /dev/tty, as ssh and sudo do to ask for a password. It must fail, and
// say so in the history: on the user's screen it would be read by no one
// but the user, and the history would say the command printed nothing.
// The terminal is one the model's commands get (unifiedexec, tty=true).
func TestUserShellCannotReachOurTerminal(t *testing.T) {
	const helper = "KCODEX_TEST_ON_TERMINAL"
	if file := os.Getenv(helper); file != "" { // the kcodex of the test
		s := Start(t.Context(), config(modeltest.New(t)))
		complete(t, s, shell(t, s, "echo Password: >/dev/tty && echo wrote"))
		if err := os.WriteFile(file, []byte(lastRecord(s)), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	file := filepath.Join(t.TempDir(), "record")
	m := unifiedexec.NewManager()
	t.Cleanup(m.Close)
	exe, err := os.Executable() // the shell runs in a directory of its own
	if err != nil {
		t.Fatal(err)
	}
	line := helper + "=" + quote(file) + " " + quote(exe) + " -test.run=" + quote("^"+t.Name()+"$")
	out, err := m.ExecTTY(t.Context(), line, t.TempDir(), 300*time.Millisecond)
	screen := out.Text(unifiedexec.DefaultMaxOutputTokens, models.TruncationPolicy{})
	for err == nil && out.SessionID != 0 { // poll until the test binary exits
		out, err = m.Write(t.Context(), out.SessionID, "", time.Second)
		screen += out.Text(unifiedexec.DefaultMaxOutputTokens, models.TruncationPolicy{})
	}
	if err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v; the screen says %q", err, screen)
	}
	if strings.Contains(screen, "Password:") {
		t.Errorf("the command wrote on the user's terminal: %q", screen)
	}
	if _, output, _ := strings.Cut(string(record), "Output:\n"); !strings.Contains(output, "/dev/tty") || strings.Contains(output, "wrote") {
		t.Errorf("the history has %q, want an error about /dev/tty", record)
	}
}

// TestUserShellIgnoresNoSignal runs this test binary as a script runs
// kcodex in the background, with SIGINT and SIGHUP ignored. A command the
// user types must die of them all the same: Ctrl-C at a prompt it starts
// must stop it, the second time as the first; the kcodex of the test must
// go on ignoring them.
func TestUserShellIgnoresNoSignal(t *testing.T) {
	const helper = "KCODEX_TEST_IGNORING_SIGNALS"
	if os.Getenv(helper) == "" {
		cmd := exec.Command("/bin/sh", "-c", `trap "" INT HUP; exec "$0" "$@"`,
			os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), helper+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	s := Start(t.Context(), config(modeltest.New(t)))
	for _, sig := range []string{"INT", "HUP", "INT"} {
		complete(t, s, shell(t, s, "kill -"+sig+" $$; echo ignored"))
		got := lastRecord(s)
		if _, output, _ := strings.Cut(got, "Output:\n"); !strings.Contains(got, "Exit code: -1\n") || strings.Contains(output, "ignored") {
			t.Errorf("SIG%s: the history has\n%s\nwant the shell killed by it, exit code -1", sig, got)
		}
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGHUP} {
			if err := syscall.Kill(os.Getpid(), sig); err != nil { // would end the test binary
				t.Fatal(err)
			}
		}
	}
}

// quote is s in single quotes, for a shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
