package vt_test

import (
	"bytes"
	"reflect"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/vt"
)

// Whatever comes: it does not break down, how it is cut makes no difference, and as
// long as no program fills the screen, all of it goes on.
func FuzzTerminal(f *testing.F) {
	for _, s := range []string{
		"plain\r\n", "\x1b[?1049h\x1b[2;5r\x1b[9L\x1b[24;80Hxy\x1b[?1049l", "\x1b[?1049h好\x1b[1;2H\x1b[@\x1b[P\x1b[1X", "\x1b[?1049h\x1b[?6h\x1b[5;9r\x1b[99B\x1bM\x1b[99T",
		"\x1b[38;5m\x1b[48;2;1m\x1b[48:2:1m\x1b[48:5m", "\x1b[?1049h\x1b[?2026$p\x1b[6n\x1b[18t\x1b]11;?\x07", "\x1b[?1049h\x1b[99999999999999999999b\x1b[;;;;H\x1b[\x1b[(\x1b(",
	} {
		f.Add([]byte(s), uint8(3))
	}
	f.Fuzz(func(t *testing.T, in []byte, n uint8) {
		var all, cut bytes.Buffer
		a, b := vt.New(24, 80, &all), vt.New(24, 80, &cut)
		_, _ = a.Write(in)
		ever := a.Full()
		for rest := in; len(rest) > 0; {
			k := min(int(n)+1, len(rest))
			_, _ = b.Write(rest[:k])
			rest = rest[k:]
			ever = ever || b.Full()
		}
		a.Close()
		b.Close()
		if !reflect.DeepEqual(a.Look(), b.Look()) || !bytes.Equal(all.Bytes(), cut.Bytes()) || a.Full() != b.Full() {
			t.Errorf("in one piece %q, %q\nin many %q, %q", a.Look().Lines, all.Bytes(), b.Look().Lines, cut.Bytes())
		}
		if !ever && !bytes.Contains(in, []byte("\x1b[?")) && !bytes.Equal(all.Bytes(), in) {
			t.Errorf("%q went on as %q", in, all.Bytes())
		}
		for _, l := range a.Look().Lines {
			if !utf8.ValidString(l) {
				t.Errorf("not text: %q", l)
			}
		}
	})
}

// A program that draws its screen over and over costs no more than one that does it
// once, and the time is not to be felt.
func TestDrawnTenThousandTimes(t *testing.T) {
	page := []byte("\x1b[H\x1b[7mCPU  MEM  NAME\x1b[m\x1b[K")
	for range 22 {
		page = append(page, "\r\n 12.5   104  a program of ours, with its arguments and all\x1b[K"...)
	}
	term := vt.New(24, 80, &bytes.Buffer{})
	_, _ = term.Write([]byte(fill))
	begin := time.Now()
	for range 10_000 {
		_, _ = term.Write(page)
	}
	if d := time.Since(begin); d > 20*time.Second {
		t.Errorf("%d bytes take %v", 10_000*len(page), d)
	}
	if n := testing.AllocsPerRun(10, func() { _, _ = term.Write(page) }); n > 200 {
		t.Errorf("%v allocations for a page", n)
	}
	t.Logf("%d bytes in %v", 10_000*len(page), time.Since(begin))
}
