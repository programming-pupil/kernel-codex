//go:build darwin || linux

package unifiedexec

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A command leads a session of its own, with a terminal or without: it
// has no way back to the terminal kcodex runs on. Codex's
// pipe_process_detaches_from_parent_session.
func TestRealCommandLeadsItsOwnSession(t *testing.T) {
	m := realManager(t)
	out, err := m.Exec(t.Context(), "echo $$; sleep 30", t.TempDir(), 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	pid := pidIn(t, out.text)
	sid, _, errno := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0)
	if errno != 0 || int(sid) != pid {
		t.Errorf("the command, %d, is in session %d (%v), want its own", pid, sid, errno)
	}
}

// TestRealPipeCommandCannotReachOurTerminal runs this test binary on a
// terminal, as a user runs kcodex, and has it start a command without
// one. The command writes to /dev/tty, as ssh and sudo do to ask for a
// password: it must fail, not write on the user's screen.
func TestRealPipeCommandCannotReachOurTerminal(t *testing.T) {
	const helper = "KCODEX_TEST_ON_TERMINAL"
	if file := os.Getenv(helper); file != "" { // the kcodex of the test
		m := realManager(t)
		out, err := m.Exec(t.Context(), "echo Password: >/dev/tty && echo wrote", t.TempDir(), DefaultExecYield)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(out.text), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	file := filepath.Join(t.TempDir(), "answer")
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), helper+"="+file)
	master := onTerminal(t, cmd)
	screen, _ := io.ReadAll(master) // to its end: EOF, or EIO on Linux
	answer, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v; the screen says %q", err, screen)
	}
	if strings.Contains(string(screen), "Password:") {
		t.Errorf("the command wrote on the user's terminal: %q", screen)
	}
	if !strings.Contains(string(answer), "/dev/tty") || strings.Contains(string(answer), "wrote") {
		t.Errorf("the model reads %q, want an error about /dev/tty", answer)
	}
}

// TestRealCommandIgnoresNoSignal runs this test binary as a script runs
// kcodex in the background, with SIGINT and SIGHUP ignored. A command it
// starts must die of them all the same, the second as the first; the
// kcodex of the test must go on ignoring them.
func TestRealCommandIgnoresNoSignal(t *testing.T) {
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
	m := realManager(t)
	for _, sig := range []string{"INT", "HUP", "INT"} {
		line := "kill -" + sig + " $$; echo ignored"
		want := map[string]int{"INT": 130, "HUP": 129}[sig]
		for mode, exec := range map[string]func(context.Context, string, string, time.Duration) (Output, error){
			"without a terminal": m.Exec, "on a terminal": m.ExecTTY,
		} {
			out, err := exec(t.Context(), line, t.TempDir(), DefaultExecYield)
			if err != nil {
				t.Fatal(err)
			}
			if out.SessionID != 0 || out.ExitCode != want {
				t.Errorf("%s, SIG%s: %q, exit code %d, want %d", mode, sig, out.text, out.ExitCode, want)
			}
		}
		for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGHUP} {
			if err := syscall.Kill(os.Getpid(), sig); err != nil { // would end the test binary
				t.Fatal(err)
			}
		}
	}
}

func killGroup(pgid int) error { return syscall.Kill(-pgid, syscall.SIGKILL) }
