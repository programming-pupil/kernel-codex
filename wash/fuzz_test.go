package wash_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/wash"
)

// strange says whether there are characters in s that paper may be wrong about.
func strange(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
		switch {
		case r < 0x7f, r > 0xad && r < 0x250, r >= 0x4e00 && r < 0xa000, r >= 0x1f600 && r < 0x1f650:
			return false
		}
		return true
	})
}

// FuzzWash: whatever comes in, in two pieces or in one, it does not stop, comes
// out the same, and is clean; washed again, it stays as it is; and it is what
// squared paper says. go test -fuzz FuzzWash ./wash
func FuzzWash(f *testing.F) {
	for _, s := range []string{"", "a\rb\x1b[K\n", "\x1b]0;t\a\x1b[2A\x1b[J", "一\b\b\xe5\x1b[1;3", "a\tb\r\tc\x1b[9C\x1b[1K!", strings.Repeat("no\n", 60), strings.Repeat("a\nb\r\n", 30) + "c\x1b[2Ad", "\x1b[?1049h\x1b[H\x1bP1\n\x1b\\"} {
		f.Add([]byte(s), 3)
	}
	far := regexp.MustCompile("[0-9]{4}")
	left := regexp.MustCompile("[\x1b\b\a]|\r(?:[^\n]|$)")
	f.Fuzz(func(t *testing.T, in []byte, cut int) {
		got := wash.String(string(in))
		cut = min(max(cut, 0), len(in))
		var b bytes.Buffer
		w := wash.New(&b)
		_, _ = w.Write(in[:cut])
		_, _ = w.Write(in[cut:])
		w.Close()
		if b.String() != got {
			t.Fatalf("%q in two pieces, at %d\n got %q\nnot %q", in, cut, b.String(), got)
		}
		if left.MatchString(got) {
			t.Fatalf("%q leaves %q", in, got)
		}
		if again := wash.String(got); again != got {
			t.Fatalf("%q washed again\n got %q\nnot %q", in, again, got)
		}
		if len(in) > 4000 || far.Match(in) || bytes.Contains(in, []byte("[kcodex: ")) || strange(string(in)) { // there is not that much paper
			return
		}
		if want := onPaper(string(in)); written(t, got) != want {
			t.Fatalf("%q\n got %q\nwant %q", in, got, want)
		}
	})
}
