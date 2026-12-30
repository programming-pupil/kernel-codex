package wash_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/wash"
)

func TestRuns(t *testing.T) {
	const refused = "connect 10.0.0.7:5432: connection refused\n"
	trace := func(n int) string {
		return strings.Repeat("Error: closed\n    at read (net.js:9)\n    at next (net.js:9)\n    at next (net.js:9)\n", n)
	}
	for _, c := range []struct{ name, in, want string }{
		{"many", "start\n" + strings.Repeat(refused, 4812) + "gave up\n",
			"start\n" + refused + "[kcodex: the line above is there 4812 times in a row, shown once]\ngave up\n"},
		{"fifty", strings.Repeat(refused, 50), refused + "[kcodex: the line above is there 50 times in a row, shown once]\n"},
		{"forty-nine", strings.Repeat(refused, 49), strings.Repeat(refused, 49)},
		{"to the end", strings.Repeat(refused, 60) + "conn", refused + "[kcodex: the line above is there 60 times in a row, shown once]\nconn"},
		{"a digit apart", strings.Repeat("try 1\ntry 2\n", 24), strings.Repeat("try 1\ntry 2\n", 24)},
		{"two that take turns", strings.Repeat("try 1\ntry 2\n", 25), "try 1\ntry 2\n[kcodex: the 2 lines above are there 25 times in a row, shown once]\n"},
		{"an error and its calls, with a line in it twice", trace(300) + "end\n", trace(1) + "[kcodex: the 4 lines above are there 300 times in a row, shown once]\nend\n"},
		{"and a part of it", trace(300) + "Error: closed\nend\n", trace(1) + "[kcodex: the 4 lines above are there 300 times in a row, shown once]\nError: closed\nend\n"},
		{"thirty lines together", strings.Repeat(numbered(30), 10), strings.Repeat(numbered(30), 10)},
		{"twenty, twice", strings.Repeat(numbered(20), 2), strings.Repeat(numbered(20), 2)},
		{"twenty, three times", strings.Repeat(numbered(20), 3), numbered(20) + "[kcodex: the 20 lines above are there 3 times in a row, shown once]\n"},
		{"no longer than it was", strings.Repeat("\n", 60), strings.Repeat("\n", 60)},
		{"many blank ones", strings.Repeat("\n", 500), "\n[kcodex: the line above is there 500 times in a row, shown once]\n"},
		{"one after the other", strings.Repeat("a\n", 90) + strings.Repeat("b\n", 80), "a\n[kcodex: the line above is there 90 times in a row, shown once]\nb\n[kcodex: the line above is there 80 times in a row, shown once]\n"},
		// The two lines above the note would be a note and a b.
		{"what is above a note is not above the next", strings.Repeat("a\n", 90) + strings.Repeat("b\na\n", 80),
			"a\n[kcodex: the line above is there 90 times in a row, shown once]\nb\na\n[kcodex: the 2 lines above are there 80 times in a row, shown once]\n"},
		{"DOS lines", strings.Repeat("ok\r\n", 70), "ok\r\n[kcodex: the line above is there 70 times in a row, shown once]\n"},
		{"the end of a line is of it", strings.Repeat("ok\r\n", 30) + strings.Repeat("ok\n", 30), strings.Repeat("ok\r\n", 30) + strings.Repeat("ok\n", 30)},
		{"drawn alike", strings.Repeat("\x1b[31mno\x1b[m\n  1%\rno \x1b[K\n", 60), "no\nno \n[kcodex: the 2 lines above are there 60 times in a row, shown once]\n"},
		{"too long to be known again", strings.Repeat(strings.Repeat("x", 9000)+"\n", 60), strings.Repeat(strings.Repeat("x", 9000)+"\n", 60)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := wash.String(c.in); got != c.want {
				t.Errorf("got %q\nwant %q", clip(got), clip(c.want))
			}
			if got := inPieces(c.in, func() int { return 7 }); got != c.want {
				t.Errorf("in pieces, got %q\nwant %q", clip(got), clip(c.want))
			}
		})
	}
}

func numbered(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "step %d of the rollout\n", i)
	}
	return b.String()
}

var note = regexp.MustCompile(`^\[kcodex: the (?:line above is|(\d+) lines above are) there (\d+) times in a row, shown once\]\n$`)

// written is out with the lines written out again that it says came again: a
// note stands for them, and says enough.
func written(t *testing.T, out string) string {
	t.Helper()
	var b strings.Builder
	var above []string // since the last note
	for l := range strings.Lines(out) {
		m := note.FindStringSubmatch(l)
		if m == nil {
			b.WriteString(l)
			above = append(above, l)
			continue
		}
		p := 1
		if m[1] != "" {
			p, _ = strconv.Atoi(m[1])
		}
		times, _ := strconv.Atoi(m[2])
		if p > len(above) {
			t.Fatalf("%q speaks of %d lines, and there are %d", l, p, len(above))
		}
		b.WriteString(strings.Repeat(strings.Join(above[len(above)-p:], ""), times-1))
		above = nil
	}
	return b.String()
}

// Nothing is lost by it: what comes again can be written out again, to the byte;
// also if somebody reads it on the way, each part for itself.
func TestRunsLoseNothing(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 93))
	shorter := 0
	for i := range 1500 {
		var in strings.Builder
		for range 1 + r.IntN(6) {
			block := make([]string, 1+r.IntN(22))
			for j := range block {
				block[j] = []string{"a\n", "b\n", "c c\n", "店\n", "\n", "}\n", "a\r\n", "conn refused\n"}[r.IntN(1+r.IntN(8))]
			}
			b := strings.Join(block, "")
			in.WriteString(strings.Repeat(b, 1+r.IntN(40)))
			in.WriteString(strings.TrimSuffix(b[:r.IntN(len(b))], "\r"))
		}
		s := in.String()
		if got := written(t, inPieces(s, func() int { return 1 + r.IntN(50) })); got != s {
			t.Fatalf("%d: %q\nwritten out %q", i, clip(s), clip(got))
		}
		var all strings.Builder
		var b bytes.Buffer
		w := wash.New(&b)
		read := func() {
			if b.Len() < 3*len(s)/4 {
				shorter++
			}
			all.WriteString(written(t, b.String()))
			b.Reset()
		}
		for rest := s; rest != ""; {
			n := min(1+r.IntN(400), len(rest))
			_, _ = w.Write([]byte(rest[:n]))
			if rest = rest[n:]; r.IntN(3) == 0 {
				w.Flush()
				read()
			}
		}
		w.Close()
		read()
		if all.String() != s {
			t.Fatalf("%d, read on the way: %q\nwritten out %q", i, clip(s), clip(all.String()))
		}
	}
	if shorter == 0 {
		t.Error("nothing got any shorter")
	}
}

// Of a few lines that come again together two may be the same. It takes a while to
// see which they are, and then it is right.
func TestRunsFindTheBlock(t *testing.T) {
	for _, block := range []string{"try\ntry\nno\n", "try\ntry\nno\nno\n"} {
		in := strings.Repeat(block, 400) + "bye\n"
		got := wash.String(in)
		want := fmt.Sprintf("[kcodex: the %d lines above are there 39", strings.Count(block, "\n"))
		if len(got) > 200 || !strings.Contains(got, want) || written(t, got) != in {
			t.Errorf("%d bytes: %q", len(got), got[:min(len(got), 400)])
		}
	}
}

// Read on the way, a line is counted once: what each reading says adds up.
func TestRunsAddUp(t *testing.T) {
	var b bytes.Buffer
	w := wash.New(&b)
	for _, n := range []int{70, 1, 200} {
		_, _ = w.Write([]byte(strings.Repeat("no route\n", n)))
		w.Flush()
	}
	want := "no route\n[kcodex: the line above is there 70 times in a row, shown once]\nno route\nno route\n[kcodex: the line above is there 200 times in a row, shown once]\n"
	if b.String() != want {
		t.Errorf("got %q\nwant %q", b.String(), want)
	}
}

// A note is known again, and nothing else is.
func TestIsNote(t *testing.T) {
	for _, n := range []string{wash.Note(1, 60), wash.Note(4, 1377), " " + strings.TrimSpace(wash.Note(2, 25))} {
		if !wash.IsNote(strings.TrimSuffix(n, "\n")) {
			t.Errorf("%q is not known", n)
		}
	}
	for _, l := range []string{"", "the line above", "[kcodex: something else]", "x " + strings.TrimSpace(wash.Note(1, 60))} {
		if wash.IsNote(l) {
			t.Errorf("%q is taken for one", l)
		}
	}
}
