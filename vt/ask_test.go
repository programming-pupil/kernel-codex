package vt_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/vt"
)

func TestAnswers(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"nobody asks", "text\x1b[5;5H\x1b[1;31m\x1b]0;title\x07", ""},
		{"whether it works", "\x1b[5n", "\x1b[0n"},
		{"where the cursor is", "\x1b[3;7H\x1b[6n", "\x1b[3;7R"},
		{"in the last column", strings.Repeat("x", 80) + "\x1b[6n", "\x1b[1;80R"},
		{"counted from the part that scrolls", "\x1b[5;9r\x1b[?6h\x1b[2;3H\x1b[6n", "\x1b[2;3R"},
		{"asked the other way", "ab\x1b[?6n", "\x1b[?1;3R"},
		{"what it is", "\x1b[c\x1b[0c", "\x1b[?1;2c\x1b[?1;2c"},
		{"what version", "\x1b[>c", "\x1b[>0;0;0c"},
		{"how large", "\x1b[18t", "\x1b[8;24;80t"},
		{"whether a mode is on", "\x1b[?1h\x1b[?1$p\x1b[?2026$p\x1b[?12345$p", "\x1b[?1;1$y\x1b[?2026;2$y\x1b[?12345;0$y"},
		{"its colors", "\x1b]11;?\x07\x1b]10;?\x1b\\", "\x1b]11;rgb:0000/0000/0000\x07\x1b]10;rgb:ffff/ffff/ffff\x1b\\"},
		{"set one: that is no question", "\x1b]11;#ffffff\x07", ""},
		// What a program writes never comes back as if it were typed: not a title, not a name.
		{"nothing of its own", "\x1b]0;rm -rf x\x07\x1b[21t\x1b]52;c;?\x07\x1bP+q524742\x1b\\\x1bP$qm\x1b\\\x1b]4;1;?\x07\x05", ""},
	} {
		for _, in := range []string{c.in, fill + c.in} {
			term, _ := write(t, in)
			if got := string(term.Answers()); got != c.want {
				t.Errorf("%s: %q\ngot  %q\nwant %q", c.name, in, got, c.want)
			}
			if got := term.Answers(); got != nil {
				t.Errorf("%s: and again: %q", c.name, got)
			}
		}
	}
	term := vt.New(24, 80, &bytes.Buffer{})
	_, _ = term.Write(bytes.Repeat([]byte("\x1b[c"), 100_000))
	if n := len(term.Answers()); n > 5000 {
		t.Errorf("%d bytes for one that asks and never reads", n)
	}
}

func TestKeys(t *testing.T) {
	const keys = "\x1b[A\x1b[B\x1b[C\x1b[D\x1b[H\x1b[Fj\x1b[5~\x1b[1;5C\r\x1b"
	term, _ := write(t, fill)
	if got := term.Keys(keys); got != keys {
		t.Errorf("as they are: %q", got)
	}
	_, _ = term.Write([]byte("\x1b[?1h\x1b="))
	if got := term.Keys(keys); got != "\x1bOA\x1bOB\x1bOC\x1bOD\x1bOH\x1bOFj\x1b[5~\x1b[1;5C\r\x1b" {
		t.Errorf("as it asked for them: %q", got)
	}
	_, _ = term.Write([]byte("\x1b[?1l"))
	if got := term.Keys(keys); got != keys {
		t.Errorf("as they were: %q", got)
	}
}

func TestPainting(t *testing.T) {
	term, _ := write(t, fill+"\x1b[?2026h\x1b[Hhalf")
	if !term.Painting() {
		t.Error("it said it is")
	}
	if _, _ = term.Write([]byte("\x1b[?2026l")); term.Painting() {
		t.Error("it said it is done")
	}
	if _, _ = term.Write([]byte("\x1b[?2026h\x1b[?1049l")); term.Painting() {
		t.Error("it left")
	}
}
