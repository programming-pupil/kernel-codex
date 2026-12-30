package wash_test

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/wash"
)

func TestSeen(t *testing.T) {
	const family = "👨\u200d👩\u200d👧"
	for _, c := range []struct{ name, in, want string }{
		{"nothing", "", ""},
		{"a line drawn anew", "  1%\r 45%\r100%\ndone\n", "100%\ndone\n"},
		{"a short one over a long one", "downloading\rdone\n", "doneloading\n"},
		{"and the rest wiped", "downloading\rdone\x1b[K\n", "done\n"},
		{"wiped first", "downloading\r\x1b[Kdone\n", "done\n"},
		{"wiped with blanks", "downloading\rdone       \n", "done       \n"},
		{"a DOS line end is a line end", "a\r\nb\r\n", "a\r\nb\r\n"},
		{"a terminal's, of a DOS file", "a\r\r\nb\r\r\n", "a\r\nb\r\n"},
		{"a return and nothing more", "a\nbc\r", "a\nbc"},
		{"a return before the end of a wiped line", "abc\r\x1b[K\nd\n", "\nd\n"},
		{"man's bold and underlined", "N\bNA\bAM\bME\bE  _\bf_\bi_\bl_\be\n", "NAME  file\n"},
		{"a step back at the start", "\b\bab\n", "ab\n"},
		{"colors", "\x1b[31mFAIL\x1b[0m a \x1b[1;38;5;208mb\x1b[m\n", "FAIL a b\n"},
		{"grep's", "\x1b[01;31m\x1b[Kapple\x1b[m\x1b[K pie\n", "apple pie\n"},
		{"the name of a color is no color", `print("\x1b[31mred\033[0m")` + "\n", `print("\x1b[31mred\033[0m")` + "\n"},
		{"a title", "\x1b]0;make: 3 of 9\aok\n\x1b]2;x\x1b\\ok\n", "ok\nok\n"},
		{"a link", "see \x1b]8;;https://shop.test/a?b=1\x1b\\the log\x1b]8;;\x1b\\.\n", "see the log.\n"},
		{"the clipboard", "a\x1b]52;c;c2VjcmV0\ab\n", "ab\n"},
		{"a picture", "a\x1b_Gf=100;" + strings.Repeat("QUJD", 40000) + "\x1b\\b\n", "ab\n"},
		{"a picture with no end takes its line", "a\x1b_G" + strings.Repeat("QUJD", 40000) + "\nb\n", "a\nb\n"},
		{"a title with no end is none", "a\x1b]0;all of this\nb\n", "a]0;all of this\nb\n"},
		{"at the end of all neither", "a\x1b]0;all of this", "a]0;all of this"},
		{"nor before the next code", "\x1b]0;xyz\rab\x1b[1m!\x1b[m\n", "ab!xyz\n"},
		{"half a code at the end", "a\x1b[3", "a[3"},
		{"a short one with a blank in it", "a\x1b Xb\x1b#8c\n", "abc\n"},
		{"no code", "a\x1b[3\x01\nb\x1b\n", "a[3\x01\nb\n"},
		{"the letters of the terminal", "\x1b(B\x1b[mok\x1b=\x1b>\x1b[?25l\x1b[?2004h\x1b[2 q\n", "ok\n"},
		{"one line up", "a: 1%\nb: 1%\n\x1b[2Aa: 9%\nb: 5%\n", "a: 9%\nb: 5%\n"},
		{"up, to the left, and down", "one\ntwo\nthree\x1b[1A\x1b[3DX\x1b[2B!\n", "one\ntwX\nthree\n   !\n"},
		{"previous line, next line", "a\nb\nc\x1b[2FA\x1b[EB\x1b[E\n", "A\nB\nc\n"},
		{"a menu", "? pick\n> x\n  y\n\x1b[2A\x1b[J  x\n> y\n", "? pick\n  x\n> y\n"},
		{"to a column", "a\x1b[5Gb\x1b[2Gc\x1b[2Cd\n", "ac  d\n"},
		{"up to the cursor", "abcdef\x1b[3D\x1b[1K\n", "    ef\n"},
		{"all of the line", "abc\x1b[2Kd\n", "   d\n"},
		{"higher than there is", "a\nb\x1b[9Ac\n", "ac\nb"},
		{"higher than a screen", strings.Repeat("x\n", 30) + "\x1b[99Ay\n", strings.Repeat("x\n", 7) + "y\n" + strings.Repeat("x\n", 22)},
		{"to a place on the screen", "ab\x1b[5;1Hcd\x1b[Hef\n", "ab\ncd\nef\n"},
		{"the screen cleared", "a\nb\x1b[2J\x1b[Hc\n", "a\nb\nc\n"},
		{"cleared at the start", "\x1b[H\x1b[2J\x1b[3Ja\n", "a\n"},
		{"an editor's screen", "a\x1b[?1049h~\x1b[2;1H~\x1b[?1049lb\n", "a\n~\n~\nb\n"},
		{"Chinese", "下载中 10%\r下载好\x1b[K\n", "下载好\n"},
		{"half of a Chinese character", "一二三\r-\n", "- 二三\n"},
		{"its second half", "一二三\r\x1b[C-\n", " -二三\n"},
		{"Chinese over letters", "abcdef\r好\n", "好cdef\n"},
		{"a picture of one", "🙂 10%\r🙂 20%\n", "🙂 20%\n"},
		{"a family is what it is", family + "\n", family + "\n"},
		{"and is drawn over", family + "!\r" + family + "?\n", family + "?\n"},
		{"an accent", "cafe\u0301\rc\n", "cafe\u0301\n"},
		{"tabs stay", "a\tb\n\t\tc\n", "a\tb\n\t\tc\n"},
		{"and are passed over", "a\tbcd\r\tX\n", "a\tXcd\n"},
		{"or broken", "a\tb\r12\n", "12      b\n"},
		{"controls stay", "a\x00b\x00\fc\n", "a\x00b\x00\fc\n"},
		{"no UTF-8 stays", "a\xffb\rc\n", "c\xffb\n"},
		{"half a character stays", "a\xe5\xa4\nb\xe5", "a\xe5\xa4\nb\xe5"},
		{"or is drawn over", "ab\r\xe5\x1b[m\xa4\n", "\xe5\xa4\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := wash.String(c.in); got != c.want {
				t.Errorf("%q\n got %q\nwant %q", c.in, clip(got), clip(c.want))
			}
			if got := inPieces(c.in, func() int { return 1 }); got != c.want {
				t.Errorf("%q, byte by byte\n got %q\nwant %q", c.in, clip(got), clip(c.want))
			}
		})
	}
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

// inPieces is in washed as it comes in, in pieces as long as size says.
func inPieces(in string, size func() int) string {
	var b bytes.Buffer
	w := wash.New(&b)
	for in != "" {
		n := min(size(), len(in))
		_, _ = w.Write([]byte(in[:n]))
		in = in[n:]
	}
	w.Close()
	return b.String()
}

// What has nothing in it to be washed comes out as it went in.
func TestPlainStays(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 93))
	words := []string{"if err != nil {", "\t}", "", "  ", "0,0,0,0", "店铺,单数", "é", "👩🏽", `"\x1b[31m"`, "\t\t// ok  ", "x\x00y", "\f", "\xff\xfe", "\xe5\xa4", "\ufeff", "a\tb"}
	for range 500 {
		var b strings.Builder
		for range r.IntN(80) {
			end := "\n"
			if r.IntN(4) == 0 {
				end = "\r\n"
			}
			b.WriteString(strings.Repeat(words[r.IntN(len(words))]+end, 1+r.IntN(4)))
		}
		if r.IntN(2) == 0 {
			b.WriteString(words[r.IntN(len(words))])
		}
		in := b.String()
		if got := inPieces(in, func() int { return 1 + r.IntN(30) }); got != in {
			t.Fatalf("%q\ncame out as %q", in, got)
		}
	}
}

// The files of this repository, read out with cat, are what they are.
func TestSourceStays(t *testing.T) {
	n := 0
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		n++
		if got := wash.String(string(b)); got != string(b) {
			t.Errorf("%s comes out changed", path)
		}
		return nil
	})
	if err != nil || n < 500 {
		t.Fatalf("%d files, %v", n, err)
	}
}

// drawing is something a program that draws may write: n strokes.
func drawing(r *rand.Rand, n int) string {
	strokes := []string{"a", "bc", "def ", " ", "店", "铺子", "é", "e\u0301", "🙂", "\t", "\n", "\n", "\r\n", "\r", "\r", "\b", "\b\b", "\x00", "\xff", "\xe5\xa4",
		"\x1b[31m", "\x1b[0m", "\x1b[K", "\x1b[K", "\x1b[1K", "\x1b[2K", "\x1b[J", "\x1b[A", "\x1b[2A", "\x1b[30A", "\x1b[B", "\x1b[3B", "\x1b[C", "\x1b[4C", "\x1b[D", "\x1b[9D",
		"\x1b[E", "\x1b[2F", "\x1b[G", "\x1b[7G", "\x1b[3`", "\x1b]0;t\a", "\x1b]8;;http://a.test\x1b\\", "\x1b(B", "\x1b[?25h", "\x1b[ q", "\x1b7", "\a"}
	rare := []string{"\x1b[H", "\x1b[2J", "\x1b[?1049h", "\x1b8", "\x1bM", "\x1b[3L", "\x1b[X", "\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n"}
	var b strings.Builder
	for range n {
		if r.IntN(60) == 0 {
			b.WriteString(rare[r.IntN(len(rare))])
			continue
		}
		b.WriteString(strokes[r.IntN(len(strokes))])
	}
	return b.String()
}

// Whatever is drawn, the washer and squared paper come to the same.
func TestLikeOnPaper(t *testing.T) {
	r := rand.New(rand.NewPCG(2, 93))
	for i := range 4000 {
		in := drawing(r, 1+r.IntN(120))
		want := onPaper(in)
		if got := inPieces(in, func() int { return 1 + r.IntN(9) }); got != want {
			t.Fatalf("%d: %q\n got %q\nwant %q", i, in, got, want)
		}
	}
}

// Somebody reads it while it comes in: what they have read then, put together
// line by line, ends as it would have at once.
func TestReadOnTheWay(t *testing.T) {
	var b bytes.Buffer
	w := wash.New(&b)
	for i, c := range []struct{ write, read string }{
		{"get a.zip\n  0%\r 45%", "get a.zip\n 45%"},
		{"", ""},
		{"\r 46%\r 80%", " 80%"},
		{"\r 80%", ""},
		{"\r100%\nunpack", "100%\nunpack"},
		{" a.zip", " a.zip"},
		{" done\r", " done"},
		{"\nnext\x1b[3", "\r\nnext"},
		{"1m red\x1b[0m \xe5\xba", " red "},
		{"\x97.\n", "店.\n"},
		{"x: 1\ny: 1\n", "x: 1\ny: 1\n"},
		{"\x1b[2Ax: 2\n\n", "x: 2\n"},
		{"\x1b[1Ay: 9\nz", "y: 9\nz"},
		{"\x1b[2A\x1b[J", "x"},
		{"q", "q"},
		{"wer\n", "wer\n"},
		// Its end was read, and then there is more of it: all of it again, or it
		// would run into the next.
		{"get b.zip ...\nget c.zip ...\n", "get b.zip ...\nget c.zip ...\n"},
		{"\x1b[2A\x1b[13C ok\n", "get b.zip ... ok\n"},
		{"\x1b[13C ok\nall", "get c.zip ... ok\nall"},
		// Another line came in between: it does not go on where it stopped.
		{"\x1b[A\x1b[10D\x1b[16C.\x1b[B\r\x1b[3C done", "get c.zip ... ok.\nall done"},
		// Only its end is wiped, which was read: that does not make it new.
		{"\x1b[A\x1b[30C\x1b[J", ""},
		{"\r\nbye\n", "bye\n"},
	} {
		_, _ = w.Write([]byte(c.write))
		w.Flush()
		if got := b.String(); got != c.read {
			t.Fatalf("%d: after %q\n got %q\nwant %q", i, c.write, got, c.read)
		}
		b.Reset()
	}
	w.Close()
	if b.Len() > 0 {
		t.Errorf("at the end came %q", b.String())
	}
}

// However often somebody reads it on the way, each line there is in the end was
// whole in what they read: it has not run into another one, and no half of it
// stands alone.
func TestReadOnTheWayLikeOnPaper(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 93))
	for i := range 4000 {
		in := drawing(r, 1+r.IntN(80))
		var b bytes.Buffer
		var reads []string
		w := wash.New(&b)
		for rest := in; rest != ""; {
			n := min(1+r.IntN(60), len(rest))
			_, _ = io.WriteString(w, rest[:n])
			rest = rest[n:]
			w.Flush()
			reads = append(reads, b.String())
			b.Reset()
		}
		w.Close()
		reads = append(reads, b.String())

		whole := map[string]bool{"": true}
		for k := range reads {
			for m := range reads[k:] {
				for l := range strings.Lines(strings.Join(reads[k:k+m+1], "")) {
					whole[strings.TrimRight(l, "\r\n")] = true
				}
			}
		}
		for l := range strings.Lines(onPaper(in)) {
			if l = strings.TrimRight(l, "\r\n"); !whole[l] {
				t.Fatalf("%d: %q\nread as %q\nnowhere is %q", i, in, reads, l)
			}
		}
	}
}

func TestManyBytes(t *testing.T) {
	var b bytes.Buffer
	w := wash.New(&b)
	write := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	for i := range 40_000 { // one line, and nothing of it but the end is kept
		write("\r%3d%% [%-40s] %d of 40,000 KB", i/400, strings.Repeat("#", i/1000), i)
	}
	write("\rok\x1b[K\n")
	bundle := strings.Repeat("function(e,t){return e+t}", 120_000) // 3 MB, and no line end
	write("%s\n", bundle)
	write("%s\rover it\n", bundle)
	zeros := strings.Repeat("\x00", 3<<20)
	write("ab\b%s\n", zeros) // none of them takes a column
	w.Close()
	want := "ok\n" + bundle + "\n" + bundle + "\nover it\na"
	got := b.String()
	if !strings.HasPrefix(got, want) {
		t.Errorf("%d bytes came out, and begin with %.100q", len(got), got)
	} else if n := strings.Count(got, "\x00"); n != len(zeros) {
		t.Errorf("%d zeros came out, not %d", n, len(zeros))
	}
}

func TestColored(t *testing.T) {
	w := wash.New(io.Discard)
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"\x1b[1mbold\x1b[0m \x1b[4munderlined\x1b[m \x1b[39;49m\n", false},
		{"\x1b[31mred", true},
		{" and on\x1b[0m\n", false},
		{"\x1b[01;32m\x1b[Kfound\x1b[m\x1b[K\n", true},
		{"\x1b[38;5;208morange\x1b[m\n", true},
		{"\x1b[48:2::9:9:9mdark\x1b[m\n", true},
		{"\x1b[97mbright\n", true},
		{"\x1b[31Aup, \x1b[>31mno color\n", false},
	} {
		_, _ = io.WriteString(w, c.in)
		if w.Flush(); w.Colored() != c.want {
			t.Errorf("%q: not %v", c.in, c.want)
		}
	}
}
