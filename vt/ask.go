package vt

import (
	"fmt"
	"strings"
)

// A program asks the terminal things, by codes, and reads the answers where it
// reads what is typed. Some it waits for: where the cursor is, to see how wide a
// character came out, or how far down to draw; what kind of terminal it is, for
// every terminal answers that, and if this answer comes and one asked for before
// it did not, there is none. With nobody to answer, each such program waits as
// long as it likes: prompt_toolkit 2 seconds, termenv 5.

// Answers is what the terminal says to the program, since it was last asked, for
// the program to read.
func (t *Terminal) Answers() []byte {
	a := t.answers
	t.answers = nil
	return a
}

func (t *Terminal) answer(format string, a ...any) {
	if len(t.answers) < longestStr { // for who asks and never reads
		t.answers = fmt.Appendf(t.answers, format, a...)
	}
}

// asked answers what "\x1b[" + private + n + between + final asks, if it does.
func (t *Terminal) asked(private, between, final byte, n int) {
	switch string([]byte{private, between, final}) {
	case "\x00\x00n":
		switch n {
		case 5:
			t.answer("\x1b[0n") // it works
		case 6:
			y, x := t.cursor()
			t.answer("\x1b[%d;%dR", y, x)
		}
	case "?\x00n":
		if n == 6 {
			y, x := t.cursor()
			t.answer("\x1b[?%d;%dR", y, x)
		}
	case "\x00\x00c":
		if n == 0 {
			t.answer("\x1b[?1;2c") // a VT100 with bold and the like, as xterm says at its least
		}
	case ">\x00c":
		if n == 0 {
			t.answer("\x1b[>0;0;0c") // of no version anybody has heard of
		}
	case "\x00\x00t":
		if n == 18 {
			t.answer("\x1b[8;%d;%dt", t.rows, t.cols)
		}
	case "?$p":
		t.answer("\x1b[?%d;%d$y", n, t.mode(n))
	}
}

// cursor is where the cursor is, counted from 1, as a program is told.
func (t *Terminal) cursor() (row, col int) {
	if t.origin {
		return t.at.y - t.top + 1, t.at.x + 1
	}
	return t.at.y + 1, t.at.x + 1
}

// mode is whether the mode n is on: 1 yes, 2 no, 0: there is none here.
func (t *Terminal) mode(n int) int {
	on := false
	switch n {
	case 1:
		on = t.appKeys
	case 6:
		on = t.origin
	case 7:
		on = !t.noWrap
	case 25:
		on = !t.hidden
	case 47, 1047, 1049:
		on = t.Full()
	case 2026:
		on = t.painting
	default:
		return 0
	}
	if on {
		return 1
	}
	return 2
}

// said takes the string under way, which ended with end.
func (t *Terminal) said(end string) {
	t.state = ground
	if t.kind != ']' {
		return
	}
	// The colors of what is written and of what it is written on: light on dark.
	what, is, _ := strings.Cut(string(t.text), ";")
	if is != "?" {
		return
	}
	switch what {
	case "10", "12":
		t.answer("\x1b]%s;rgb:ffff/ffff/ffff%s", what, end)
	case "11":
		t.answer("\x1b]11;rgb:0000/0000/0000%s", end)
	}
}

// Keys is what is to be typed for s, which has the arrow keys, Home and End as
// they mostly are, "\x1b[A". A program can ask for them to be another way, "\x1bOA",
// and most that fill the screen do: on a keyboard, that is the terminal's to
// know. One that is asked for the one and gets the other takes it for three
// keys, and the first is Esc.
func (t *Terminal) Keys(s string) string {
	if !t.appKeys {
		return s
	}
	return appKeys.Replace(s)
}

var appKeys = strings.NewReplacer("\x1b[A", "\x1bOA", "\x1b[B", "\x1bOB", "\x1b[C", "\x1bOC", "\x1b[D", "\x1bOD", "\x1b[H", "\x1bOH", "\x1b[F", "\x1bOF")
