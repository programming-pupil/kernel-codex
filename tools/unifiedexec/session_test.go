//go:build darwin || linux

package unifiedexec

import (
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

func killGroup(pgid int) error { return syscall.Kill(-pgid, syscall.SIGKILL) }
