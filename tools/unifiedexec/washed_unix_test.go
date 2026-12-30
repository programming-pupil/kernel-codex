//go:build unix

package unifiedexec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/wash"
)

// TestRealCommandWashed: a real command, on a pipe and on a terminal: what it
// drew over is gone, what it asked, what was typed, and the ends of the lines are
// there.
func TestRealCommandWashed(t *testing.T) {
	const line = `i=0; while [ $i -lt 300 ]; do printf '\r%3d of 300 [\033[32m%s\033[0m]' $i '##'; i=$((i+1)); done
printf '\r\033[K'; echo done; printf 'go on? '; read x && echo "you said $x"; yes no | head -n 80; exit 4`
	m := realManager(t)
	out, err := m.Run(t.Context(), Command{Line: line, Dir: t.TempDir(), Wash: true}, 30*time.Second)
	if want := "done\ngo on? no\nno\n" + wash.Note(1, 79); err != nil || out.ExitCode != 4 || out.text != want {
		t.Errorf("%v, exit code %d, %q\nwant %q", err, out.ExitCode, out.text, want)
	}

	out, err = m.Run(t.Context(), Command{Line: line, Dir: t.TempDir(), TTY: true, Wash: true}, minYield)
	if err != nil || out.SessionID == 0 {
		t.Fatalf("got %+v, %v", out, err)
	}
	var drawn []string // what is on the last line, as often as somebody looks
	for s, deadline := m.lookup(out.SessionID), time.Now().Add(time.Minute); !strings.HasSuffix(out.text, "go on? "); time.Sleep(10 * time.Millisecond) {
		if drawn = append(drawn, out.text); time.Now().After(deadline) {
			t.Fatalf("it wrote %q", drawn)
		}
		out.text = s.cmd.take().text()
	}
	if out.text = strings.TrimPrefix(out.text, "done\r\n"); out.text != "go on? " {
		t.Errorf("it asks %q", out.text)
	}
	out, err = m.Write(t.Context(), out.SessionID, "yes\n", 30*time.Second)
	if want := "yes\r\nyou said yes\r\nno\r\n" + wash.Note(1, 80); err != nil || out.ExitCode != 4 || out.text != want {
		t.Errorf("on a terminal: %v, exit code %d, %q\nwant %q", err, out.ExitCode, out.text, want)
	}
}

// TestWashedInLittleMemory: a line of 4 MB, a line drawn over 100,000 times, a
// line that comes 300,000 times: what is held is little, and all of it comes out.
func TestWashedInLittleMemory(t *testing.T) {
	const line = `yes function | head -n 400000 | tr '\n' ';'; echo; yes '50%' | head -n 100000 | tr '\n' '\r'; echo ready; yes again | head -n 300000`
	out, err := realManager(t).Run(t.Context(), Command{Line: line, Dir: t.TempDir(), Wash: true}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	end := "\nready\nagain\n" + wash.Note(1, 300_000)
	if out.ExitCode != 0 || !strings.HasPrefix(out.text, "function;function;") || !strings.HasSuffix(out.text, "function;"+end) {
		t.Errorf("exit code %d, %d bytes, the last %q", out.ExitCode, len(out.text), out.text[max(0, len(out.text)-200):])
	}
	if want := len("function;")*400_000 + len(end) - maxOutputBytes; out.omitted != want {
		t.Errorf("%d bytes dropped, want %d", out.omitted, want)
	}
	if raw := out.Data(nil).Output; !strings.HasSuffix(raw, strings.Repeat("again\n", 80_000)) || !strings.Contains(raw, fmt.Sprintf("... %d bytes omitted ...", 400_000*9+1+100_000*4+6+300_000*6-maxOutputBytes)) {
		t.Errorf("a script gets %d bytes, the last %q", len(raw), raw[len(raw)-60:])
	}
}

// TestLastWordsAreRead: a command exits with its last words in the pipe, and kcodex
// is behind, still washing what came before. They are read all the same, whether
// something it started holds the pipe open or not, writes to it or not.
func TestLastWordsAreRead(t *testing.T) {
	dir := t.TempDir()
	// Lines of 3,000 columns, all but the last of them skipped: quick to write and
	// slow to wash. When the command exits, the pipe is full.
	slow := strings.Repeat("\x1b[2999Cx\n", 9000) + "last words\n"
	if err := os.WriteFile(filepath.Join(dir, "slow"), []byte(slow), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		line string
		tty  bool
	}{
		{"cat slow", false},
		{"sleep 60 & cat slow", false},
		{"cat slow; yes &", false},
		{"cat slow", true},
		{"sleep 60 & cat slow", true},
	} {
		run, want := Command{Line: tt.line, Dir: dir, Wash: true}, slow
		start := run.start
		if tt.tty {
			start, want = run.startTTY, strings.ReplaceAll(slow, "\n", "\r\n")
		}
		c, err := start()
		if err != nil {
			t.Fatal(err)
		}
		<-c.exited
		exited := time.Now()
		got := c.take().raw.text()
		if !strings.HasPrefix(got, want) || len(got) > len(want) && !strings.Contains(tt.line, "yes") {
			t.Errorf("%s, on a terminal: %v: %d bytes as they came, the last of them %q; want %d", tt.line, tt.tty, len(got), got[max(0, len(got)-20):], len(want))
		}
		select {
		case <-c.closed:
		default:
			t.Errorf("%s, on a terminal: %v: %v after it exited, its output is still being read", tt.line, tt.tty, time.Since(exited))
		}
		c.stop(true)
	}
}
