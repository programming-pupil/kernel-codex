//go:build darwin || linux

package unifiedexec

import (
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/wash"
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

// TestRealOutputIsNoScreen: what a command without a terminal writes is no screen, though
// it looks like one, a recording it copies, say; and nobody answers it.
func TestRealOutputIsNoScreen(t *testing.T) {
	out, err := realManager(t).Run(t.Context(), Command{Line: `printf 'one\033[?1049h\033[6n\033[5;5Htwo\n'`, Dir: t.TempDir(), Wash: true, Screen: true}, DefaultExecYield)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := body(t, out), wash.String("one\x1b[?1049h\x1b[6n\x1b[5;5Htwo\n"); got != want || !strings.Contains(got, "one") {
		t.Errorf("the model reads %q, want %q", got, want)
	}
}

// TestRealLastScreen: a program that draws and draws, and ends without a pause, or leaves the
// screen as it is: the model sees the last of it, also if whoever reads it is behind.
func TestRealLastScreen(t *testing.T) {
	const draws = `printf '\033[?1049h'; i=0; while [ $i -lt 3000 ]; do printf '\033[H\033[2J%60s\033[3;3Hframe %d' x $i; i=$((i+1)); done`
	for _, c := range []struct{ line, want string }{
		{draws, "What was on it:]\n" + strings.Repeat(" ", 59) + "x\n\n  frame 2999"},
		{draws + `; printf '\033[?1049lbye'`, "bye"},
	} {
		out, err := realManager(t).Run(t.Context(), Command{Line: c.line, Dir: t.TempDir(), TTY: true, Wash: true, Screen: true}, 20*time.Second)
		if err != nil || out.SessionID != 0 {
			t.Fatalf("%+v, %v", out, err)
		}
		if got := body(t, out); !strings.HasSuffix(got, c.want) {
			t.Errorf("the model reads %q, want it to end with %q", got, c.want)
		}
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

// TestRealTerminalKind: only a command whose screen is kept is told that it can draw on it,
// also after a snapshot of the shell's; and what the user sets stands.
func TestRealTerminalKind(t *testing.T) {
	m := realManager(t)
	const show = `printf '%s|%s|%s\n' "$TERM" "$PAGER" "$NO_COLOR"`
	for _, c := range []struct {
		name string
		c    Command
		want string
	}{
		{"on a terminal, its screen kept", Command{TTY: true, Screen: true}, "xterm-256color|cat|1"},
		{"on a terminal", Command{TTY: true}, "dumb|cat|1"},
		{"on none", Command{Screen: true}, "dumb|cat|1"},
		{"the user says what it is", Command{TTY: true, Screen: true, Env: shellenv.Env{Policy: shellenv.Policy{Set: map[string]string{"TERM": "vt100"}}}}, "vt100|cat|1"},
		{"kcodex runs on another", Command{TTY: true, Screen: true, Env: shellenv.Env{Base: []string{"PATH=/usr/bin:/bin", "TERM=screen", "PAGER=less"}}}, "xterm-256color|cat|1"},
	} {
		c.c.Line, c.c.Dir = show, t.TempDir()
		out, err := m.Run(t.Context(), c.c, 10*time.Second)
		if got := strings.TrimSpace(out.text); err != nil || got != c.want {
			t.Errorf("%s: %v, %q, want %q", c.name, err, got, c.want)
		}
		again := map[string]string{}
		for _, v := range c.c.again() {
			again[v[0]] = v[1]
		}
		want, _, _ := strings.Cut(c.want, "|")
		if got, set := again["TERM"]; set == (c.c.Env.Policy.Set != nil) || set && got != want {
			t.Errorf("%s: after a snapshot %q, %v", c.name, got, set)
		}
	}
	for _, v := range execEnv {
		if v[0] == "TERM" && v[1] != "dumb" {
			t.Error("the others got it too")
		}
	}
}
