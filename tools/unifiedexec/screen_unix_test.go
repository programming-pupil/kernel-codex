//go:build darwin || linux

package unifiedexec

import (
	"strings"
	"testing"
	"time"
)

// asker is a program that fills the screen, as short as can be: it reads keys as they
// come (stty raw), asks where the cursor is, waits for the answer, up to its R, and then
// takes what the first arrow key typed is, three bytes. It shows both, as od has them.
const asker = `stty raw -echo
printf '\033[?1049h\033[?1h\033[H\033[2J\033[7mready\033[m\033[4;9H\033[6n'
answer=; while [ "${answer%R}" = "$answer" ]; do answer=$answer$(dd bs=1 count=1 2>/dev/null); done
printf '\033[1;1Hanswer %s\033[K' "$(printf %s "$answer" | od -An -c | tr -d ' \n')"
key=$(dd bs=1 count=1 2>/dev/null)$(dd bs=1 count=1 2>/dev/null)$(dd bs=1 count=1 2>/dev/null)
printf '\033[2;1Hkey %s' "$(printf %s "$key" | od -An -c | tr -d ' \n')"
dd bs=1 count=1 >/dev/null 2>&1
printf '\033[?1049lbye\r\n'`

// polled polls session id until what the model reads has want.
func polled(t *testing.T, m *Manager, out Output, want string) string {
	t.Helper()
	s := m.lookup(out.SessionID)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := m.finish(Output{}, s, s.cmd, nil)
		if b := body(t, got); strings.Contains(b, want) {
			return b
		} else if time.Now().After(deadline) || got.SessionID == 0 {
			t.Fatalf("the model reads %q, want %q", b, want)
		}
	}
}

func TestRealProgramThatAsks(t *testing.T) {
	m := realManager(t)
	out, err := m.Run(t.Context(), Command{Line: asker, Dir: t.TempDir(), TTY: true, Wash: true, Screen: true}, minYield)
	if err != nil || out.SessionID == 0 {
		t.Fatalf("got %+v, %v", out, err)
	}
	polled(t, m, out, "answer 033[4;9R\n") // "ready" was there first
	if _, err = m.Write(t.Context(), out.SessionID, "\x1b[B", 0); err != nil {
		t.Fatal(err)
	}
	if got := polled(t, m, out, "key 033OB"); strings.Contains(got, "ready") {
		t.Errorf("the model reads %q", got)
	}
	out, err = m.Write(t.Context(), out.SessionID, "q", 10*time.Second)
	if err != nil || out.SessionID != 0 || body(t, out) != "bye\r\n" {
		t.Errorf("it left: %+v, %v: %q", out, err, body(t, out))
	}
}

// TestRealTerminalFullOfInputIsStillRead: a program that asks and asks, and reads none
// of the answers, has its output read all the same, and is told nothing it did not ask.
func TestRealTerminalFullOfInputIsStillRead(t *testing.T) {
	m := realManager(t)
	line := `stty raw -echo; i=0; while [ $i -lt 3000 ]; do printf '\033[6n\033[c'; i=$((i+1)); done; echo done`
	out, err := m.Run(t.Context(), Command{Line: line, Dir: t.TempDir(), TTY: true, Screen: true}, 20*time.Second)
	if err != nil || out.SessionID != 0 || !strings.HasSuffix(body(t, out), "done\n") {
		t.Errorf("%+v, %v: %.200q", out, err, body(t, out))
	}
}

// TestRealTerminalNobodyAnswers: without a screen nobody answers, as before.
func TestRealTerminalNobodyAnswers(t *testing.T) {
	m := realManager(t)
	line := `stty raw -echo min 0 time 3; printf '\033[6n'; dd bs=20 count=1 2>/dev/null | wc -c | tr -d ' '`
	for _, screen := range []bool{false, true} {
		out, err := m.Run(t.Context(), Command{Line: line, Dir: t.TempDir(), TTY: true, Wash: true, Screen: screen}, 20*time.Second)
		if want := map[bool]string{false: "0", true: "6"}[screen]; err != nil || !strings.HasSuffix(strings.TrimSpace(body(t, out)), want) {
			t.Errorf("screen %v: %v, %q", screen, err, body(t, out))
		}
	}
}
