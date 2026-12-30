package vt_test

import (
	"bytes"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/vt"
)

// in is what a program writes; it fills the screen first, unless it says otherwise.
func write(t *testing.T, in string) (*vt.Terminal, string) {
	t.Helper()
	var out bytes.Buffer
	term := vt.New(24, 80, &out)
	if n, err := term.Write([]byte(in)); n != len(in) || err != nil {
		t.Fatalf("Write: %d, %v", n, err)
	}
	return term, out.String()
}

const fill = "\x1b[?1049h"

// rows are the rows of a screen, by number, from 1.
func at(rows map[int]string) []string {
	var l []string
	for y := range 24 {
		l = append(l, rows[y+1])
	}
	for len(l) > 0 && l[len(l)-1] == "" {
		l = l[:len(l)-1]
	}
	return l
}

func TestScreen(t *testing.T) {
	x80 := strings.Repeat("x", 80)
	for _, c := range []struct {
		name, in string
		want     map[int]string
	}{
		{"goes to where it is told to", "\x1b[3;5Hhere\x1b[2;1Hthere\x1b[Hfirst", map[int]string{1: "first", 2: "there", 3: "    here"}},
		{"numbers too big stop at the edge", "\x1b[999;999Hx\x1b[0;0Hy", map[int]string{1: "y", 24: strings.Repeat(" ", 79) + "x"}},
		// The one that is easiest to get wrong.
		{"the last column: it stays there", x80 + "\ry", map[int]string{1: "y" + x80[1:]}},
		{"and the next one goes below", x80 + "y", map[int]string{1: x80, 2: "y"}},
		{"and nothing scrolls for the very last place", "top\x1b[24;1H" + x80, map[int]string{1: "top", 24: x80}},
		{"but one more, and it does", "top\x1b[2;1Hsecond\x1b[24;1H" + x80 + "y", map[int]string{1: "second", 23: x80, 24: "y"}},
		{"a backspace there goes back one, not two", x80 + "\bz", map[int]string{1: x80[1:79] + "z" + "x"}},
		{"erased from there: the last one is", x80 + "\x1b[K", map[int]string{1: x80[1:]}},
		{"no wrap: the last column is written over", "\x1b[?7l" + x80 + "yz", map[int]string{1: x80[1:] + "z"}},
		{"two columns do not fit into one", "\x1b[1;80H好", map[int]string{2: "好"}},

		{"what scrolls is a part of it", "head\x1b[2;4r\x1b[2;1Ha\r\nb\r\nc\r\nd\x1b[24;1Hfoot", map[int]string{1: "head", 2: "b", 3: "c", 4: "d", 24: "foot"}},
		{"and up", "head\x1b[2;4r\x1b[2;1Ha\r\nb\r\nc\x1b[2;1H\x1bMz", map[int]string{1: "head", 2: "z", 3: "a", 4: "b"}},
		{"below it, nothing does", "\x1b[1;3r\x1b[24;1Hx\n\ny", map[int]string{24: "xy"}},
		{"lines come in", "a\r\nb\r\nc\x1b[2;1H\x1b[2Lx", map[int]string{1: "a", 2: "x", 4: "b", 5: "c"}},
		{"and go", "a\r\nb\r\nc\r\nd\x1b[2;1H\x1b[2M", map[int]string{1: "a", 2: "d"}},
		{"characters come in", "abcd\x1b[1;2H\x1b[2@", map[int]string{1: "a  bcd"}},
		{"and go", "abcd\x1b[1;2H\x1b[2P", map[int]string{1: "ad"}},
		{"and make room", "abcd\x1b[1;2H\x1b[4hXY\x1b[4lZ", map[int]string{1: "aXYZcd"}},
		{"a hole is made", "abcd\x1b[1;2H\x1b[2X", map[int]string{1: "a  d"}},

		{"erased to the end, and all of it", "a\r\nb\r\nc\x1b[2;1H\x1b[Jz\x1b[2Jy", map[int]string{2: " y"}},
		{"kept, and got back", "\x1b[5;5H\x1b7\x1b[Hx\x1b8y\x1b[2;2H\x1b[s\x1b[9;9H\x1b[uz", map[int]string{1: "x", 2: " z", 5: "    y"}},
		{"tabs", "a\tb\x1b[1;5H\x1bH\ra\tc\x1b[3g\rd\te", map[int]string{1: "d   c   b" + strings.Repeat(" ", 70) + "e"}},
		{"said again", "-\x1b[5b", map[int]string{1: "------"}},

		{"a box", "\x1b(0lqk\r\nx\x1b(B \x1b(0x\r\nmqj\x1b(Bq", map[int]string{1: "┌─┐", 2: "│ │", 3: "└─┘q"}},
		{"a box, the other way", "\x1b)0\x0elqk\x0flqk", map[int]string{1: "┌─┐lqk"}},
		{"half of one is none", "好人\x1b[1;2Hx", map[int]string{1: " x人"}},
		{"pictures, and accents", "🚀e\u0301!", map[int]string{1: "🚀e\u0301!"}},

		{"what it does not know goes, and nothing else", "a\x1b[?9999hb\x1b[>4;2mc\x1b[1;2;3zd\x1b]0;title\x07e\x1bP+q544e\x1b\\f\x1b[?25$pg", map[int]string{1: "abcdefg"}},
		{"a code that is broken off", "a\x1b[12\x18b\x1b[3\x1b[1;5Hc\x1b[中", map[int]string{1: "ab  c中"}},
		{"control characters within one", "ab\x1b[\r1Cx", map[int]string{1: "ax"}},
		{"far too long", "a\x1b[" + strings.Repeat("1;", 200) + "Hb", map[int]string{1: "ab"}},
		{"started anew", "\x1b[2;5r\x1b[?6h\x1b[7m\x1b(0q\x1b[!p\x1b[1;2Hq", map[int]string{1: " q", 2: "⟦─⟧"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			term, _ := write(t, fill+c.in)
			got := term.Look()
			if want := at(c.want); !slices.Equal(got.Lines, want) {
				t.Errorf("%q\ngot  %q\nwant %q", c.in, got.Lines, want)
			}
		})
	}
}

// What is written while no program fills the screen goes on as it came, to the byte.
func TestOrdinaryOutputGoesOn(t *testing.T) {
	for _, in := range []string{
		"make: done\r\n", "10%\r\x1b[K20%\r\n", "\x1b[1;31mred\x1b[0m\n", "\x1b[3;5Hthere\x1b[2J\x1b[H", "\x1b]0;title\x07x\x1b]8;;http://a.test\x1b\\link",
		"\x00\xff\xc3(\x80", "a\x1b[12\x18b", "\x1b", "\x1b[12;", "\x1b(", "\x1b]0;never ends", "\x1b[" + strings.Repeat("1;", 200) + "H", "\x1b[?25l\x1b[6n\x1b[c",
		"半个\xe4\xbd", "\x1b[?1049l", "\x1b[?104", "\x1bc",
		"\x1b[3\x1b[31mred", "\x1b\x1b[A", "\x1b(\x1b]0;t\x07", "\x1b[3é", "\x1b[12\r3m", // one is broken off by the next
	} {
		var out bytes.Buffer
		term := vt.New(24, 80, &out)
		for i := range len(in) {
			_, _ = term.Write([]byte{in[i]})
		}
		term.Close()
		if out.String() != in {
			t.Errorf("%q\ncame out as %q", in, out.String())
		}
		if term.Full() {
			t.Errorf("%q fills the screen", in)
		}
	}
}

// What is on the other screen stays there; what is before it and after goes on.
func TestThereAndBack(t *testing.T) {
	for _, mode := range []string{"47", "1047", "1049", "1049;25"} {
		term, out := write(t, "before\r\n\x1b[?"+mode+"hdrawn\x1b[5;5Hthere")
		if got := term.Look().Lines; !term.Full() || out != "before\r\n" || len(got) != 5 || got[4] != "    there" {
			t.Errorf("%s: full %v, passed %q, %q", mode, term.Full(), out, got)
		}
		_, _ = term.Write([]byte("\x1b[?" + mode + "lafter"))
		if term.Full() {
			t.Errorf("%s: still full", mode)
		}
	}
	// The one that comes back has what it had, and the cursor is where it was.
	term, out := write(t, "$ vim\r\n\x1b[?1049h\x1b[H~\r\n~\x1b[?1049l$ ")
	if got := term.Look().Lines; out != "$ vim\r\n$ " || !slices.Equal(got, []string{"$ vim", "$"}) {
		t.Errorf("passed %q, %q", out, got)
	}
	// One that fills it starts another: a new page. Then it draws its own again.
	if term, _ = write(t, fill+"one\x1b[?1049h\x1b[2;1Htwo"); !slices.Equal(term.Look().Lines, []string{"", "two"}) {
		t.Errorf("%q", term.Look().Lines)
	}
	// And one that breaks down, and the user has the terminal start anew.
	if term, out = write(t, fill+"half dra\x1bcnew"); term.Full() || out != "\x1bcnew" {
		t.Errorf("full %v, passed %q", term.Full(), out)
	}
}

func TestLook(t *testing.T) {
	for _, c := range []struct {
		name, in string
		lines    []string
	}{
		{"nothing stands out", "a\r\nb", []string{"a", "b"}},
		{"the other way round", "  one\r\n\x1b[7m  two   \x1b[27m|\r\n  three", []string{"  one", " ⟦two⟧  |", "  three"}},
		{"with no room for the marks", "a\x1b[7mb\x1b[mc", []string{"a⟦b⟧c"}},
		{"two of them", "\x1b[7mYes\x1b[m  No  \x1b[7mMaybe", []string{"⟦Yes⟧ No ⟦Maybe⟧"}},
		{"next to each other", "\x1b[7mYes\x1b[m \x1b[7mNo\x1b[m!", []string{"⟦Yes⟧⟦No⟧!"}},
		{"only blanks", "a\x1b[7m   \x1b[mb", []string{"a   b"}},
		{"on another ground", "one\r\n\x1b[44mtwo\x1b[m\r\nthree", []string{"one", "⟦two⟧", "three"}},
		{"on another color of many", "\x1b[48;5;250mone  \r\n\x1b[48;5;31mtwo  \x1b[48;5;250m\r\nthree", []string{"one", "⟦two⟧", "three"}},
		{"the first of them", "title\r\n\x1b[44mone  \x1b[46m\r\ntwo  \r\nthree", []string{"title", "⟦one⟧", "two", "three"}},
		{"a menu in a window", strings.Repeat("\x1b[47m          \r\n", 9) + "\x1b[3;3Hone  \x1b[4;3H\x1b[44mtwo  \x1b[47m\x1b[5;3Hthree\x1b[8;3H\x1b[44m<Ok>\x1b[47m <No>", []string{"", "", "  one", " ⟦two⟧", "  three", "", "", " ⟦<Ok>⟧<No>"}},
		{"on another color of all", "\x1b[48;2;9;9;9mone  \r\n\x1b[48:2::1:2:3mtwo  \x1b[48;2;9;9;9m\r\nthree", []string{"one", "⟦two⟧", "three"}},
		{"what a color is written in is not its ground", "one\r\n\x1b[38;5;7;1mtwo\x1b[38;2;7;7;7mthree\x1b[m\r\nfour", []string{"one", "twothree", "four"}},
		{"a block on one ground", "one\r\n\x1b[44mtwo  \r\nthree\x1b[m\r\nfour", []string{"one", "two", "three", "four"}},
		{"every other row", strings.Repeat("\x1b[40mdark\x1b[m\r\nlight\r\n", 9), slices.Repeat([]string{"dark", "light"}, 9)},
		{"in Chinese", "\x1b[7m好人\x1b[m卡", []string{"⟦好人⟧卡"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			term, _ := write(t, fill+c.in)
			got := term.Look()
			if !slices.Equal(got.Lines, c.lines) || got.Marked != strings.Contains(strings.Join(c.lines, ""), "⟦") {
				t.Errorf("%q\ngot  %q, %v\nwant %q", c.in, got.Lines, got.Marked, c.lines)
			}
		})
	}
}

func TestCursor(t *testing.T) {
	x80 := strings.Repeat("x", 80)
	for _, c := range []struct {
		in            string
		row           int
		before, after string
	}{
		{"", 1, "", ""},
		{"\x1b[3;9H", 3, "", ""},
		{"Name: ", 1, "Name: ", ""},
		{"coffee 560\x1b[3D", 1, "coffee ", "560"},
		{"  two\r", 1, "", "  two"},
		{"\x1b[7mcoffee 560\x1b[m\x1b[3D", 1, "coffee ", "560"},
		{x80, 1, x80, ""},
		{x80 + "\x1b[1;80H", 1, x80[1:], "x"},
		{"好人\x1b[1;3H", 1, "好", "人"},
		{"a\x1b[?25l", 0, "", ""},
		{"a\x1b[?25l\x1b[?25h", 1, "a", ""},
	} {
		term, _ := write(t, fill+c.in)
		if p := term.Look(); p.Row != c.row || p.Before != c.before || p.After != c.after {
			t.Errorf("%q: row %d, %q, %q", c.in, p.Row, p.Before, p.After)
		}
	}
}

// drawing is what a program might write, and what none would: n things.
func drawing(r *rand.Rand, n int) string {
	texts := []string{"a", "word ", "x", "好", "人们", "🚀", "é", "e\u0301", "q", "lqk", "~", "\t", "\r\n", "\n", "\r", "\b", "\b\b", strings.Repeat("=", 79), strings.Repeat("-", 81)}
	finals := "ABCDEFGHIJKLMPSTXZ`@abdefgrsuH H K J r m"
	var b strings.Builder
	for range n {
		switch k := r.IntN(20); {
		case k < 8:
			b.WriteString(texts[r.IntN(len(texts))])
		case k < 15:
			f := finals[r.IntN(len(finals))]
			switch f {
			case ' ':
				fmt.Fprintf(&b, "\x1b[%d;%dH", r.IntN(26), r.IntN(82))
			case 'r':
				fmt.Fprintf(&b, "\x1b[%d;%dr", r.IntN(20), r.IntN(26))
			case 'm':
				b.WriteString([]string{"\x1b[7m", "\x1b[27m", "\x1b[m", "\x1b[44m", "\x1b[41;7m", "\x1b[49m", "\x1b[0;42m"}[r.IntN(7)])
			case 'J', 'K', 'g':
				fmt.Fprintf(&b, "\x1b[%d%c", r.IntN(4), f)
			default:
				fmt.Fprintf(&b, "\x1b[%s%c", []string{"", "0", "1", "2", "3", "5", "9", "40", "100"}[r.IntN(9)], f)
			}
		case k < 18:
			short := []string{"7", "8", "D", "E", "M", "H", "(0", "(B", ")0", ")B", "=", ">", "[4h", "[4l", "[?7l", "[?7h", "[?6h", "[?6l", "[?25l", "[?25h", "[!p"}
			b.WriteString("\x1b" + short[r.IntN(len(short))])
			if r.IntN(6) == 0 {
				b.WriteString([]string{"\x0e", "\x0f"}[r.IntN(2)])
			}
		case k == 18:
			b.WriteString([]string{"\x1b[?1049h", "\x1b[?1049h", "\x1b[?1049l", "\x1b[?47h", "\x1b[?47l", "\x1b[?1047h", "\x1b[?1047l", "\x1b[?1048h", "\x1b[?1048l"}[r.IntN(9)])
		default:
			b.WriteString([]string{"\x1b]0;a title\x07", "\x1bP1$r0m\x1b\\", "\x1b[?2026h", "\x1b[>1u", "\x1b[1;2;3;4;5T", "\x1bc", "\x1b[?1h"}[r.IntN(7)])
		}
	}
	return b.String()
}

// Whatever is written, in whatever pieces, comes to what it comes to on paper.
func TestLikeOnPaper(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 94))
	full := 0
	for i := range 6000 {
		in := drawing(r, 1+r.IntN(120))
		if i%3 > 0 {
			in = fill + in
		}
		var out bytes.Buffer
		term := vt.New(24, 80, &out)
		for rest := in; rest != ""; {
			n := min(1+r.IntN(1+r.IntN(40)), len(rest))
			_, _ = term.Write([]byte(rest[:n]))
			rest = rest[n:]
		}
		term.Close()
		checkOnPaper(t, in, term, out.String())
		if term.Full() {
			full++
		}
		if t.Failed() {
			t.Fatalf("number %d", i)
		}
	}
	if full < 2000 || full > 5000 {
		t.Errorf("%d of them end with the screen filled: they are to be mixed", full)
	}
}

func checkOnPaper(t *testing.T, in string, term *vt.Terminal, passed string) {
	t.Helper()
	d := onPaper(in)
	rows := d.rows()
	p := term.Look()
	want := make([]string, 0, high)
	for y, row := range rows {
		want = append(want, row)
		if y < len(p.Lines) {
			// Marks may stand in the place of a blank: they are looked at on their own.
			if got := strings.NewReplacer(vt.Open, "", vt.Close, "").Replace(p.Lines[y]); squeeze(got) != squeeze(row) {
				t.Errorf("%q\nrow %d is %q\nwant   %q", in, y+1, p.Lines[y], row)
			}
			if got, want := turned(p.Lines[y]), d.turned(y); want != "" && !strings.Contains(got, want) {
				t.Errorf("%q\nrow %d stands out as %q, want %q", in, y+1, got, want)
			}
		} else if row != "" {
			t.Errorf("%q\nrow %d is not there, want %q", in, y+1, row)
		}
	}
	if term.Full() != (d.on == 1) || passed != d.passed.String() {
		t.Errorf("%q\nfull %v, passed %q\nwant %v, %q", in, term.Full(), passed, d.on == 1, d.passed.String())
	}
	if d.hidden != (p.Row == 0) || p.Row > 0 && (p.Row != d.pen.y+1 || squeeze(p.Before+p.After) != squeeze(want[d.pen.y])) {
		t.Errorf("%q\ncursor in %d, %q %q; want %d", in, p.Row, p.Before, p.After, d.pen.y+1)
	}
}

func squeeze(s string) string { return strings.ReplaceAll(s, " ", "") }

// turned is what is between marks in l, without blanks.
func turned(l string) string {
	var b strings.Builder
	for i, part := range strings.Split(l, vt.Open) {
		if in, _, ok := strings.Cut(part, vt.Close); ok && i > 0 {
			b.WriteString(in)
		}
	}
	return squeeze(b.String())
}

var update = flag.Bool("update", false, "write the .txt files in testdata anew: then look at each of them")

// What real programs wrote on a terminal of 24 rows and 80 columns, up to a key:
// vim 9.1, less 668, pico 5.09, and a menu in Python's curses, on macOS 26, with
// made-up files. The .txt files were compared with what the program looked like, and,
// character by character, with what GNU screen 4.00.03 has on its screen for the same
// bytes (but for a picture, which it does not know).
func TestRealPrograms(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.bin")
	if len(files) != 5 {
		t.Fatalf("%d files", len(files))
	}
	for _, f := range files {
		in, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		term, _ := write(t, string(in))
		p := term.Look()
		got := fmt.Sprintf("%s\n--\nrow %d, %q, %q; full %v\n", strings.Join(p.Lines, "\n"), p.Row, p.Before, p.After, term.Full())
		name := strings.TrimSuffix(f, ".bin") + ".txt"
		if *update {
			if err := os.WriteFile(name, []byte(got), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(name)
		if err != nil || got != string(want) {
			t.Errorf("%s: %v\ngot\n%s\nwant\n%s", f, err, got, want)
		}
		checkOnPaper(t, string(in), term, "")
	}
}

// TestLast: which of what stands out was drawn last, and only if that says something.
func TestLast(t *testing.T) {
	const list = "\x1b[2;3H\x1b[7mtwo\x1b[m\x1b[3;3Hthree"
	for _, c := range []struct{ name, in, want string }{
		{"nothing stands out", "one\r\ntwo", ""},
		{"only one does", list, ""},
		{"a question on top of a list, further up", list + "\x1b[1;9H\x1b[7mNo\x1b[m Yes", "No"},
		{"further down", list + "\x1b[1;9HSure?\x1b[5;9H\x1b[7mNo\x1b[m Yes", "No"},
		{"with a character of two columns", list + "\x1b[1;9H\x1b[7m不 好\x1b[m", "不 好"},
		{"then the list goes on", list + "\x1b[1;9H\x1b[7mNo\x1b[m\x1b[2;3Htwo\x1b[3;3H\x1b[7mthree\x1b[m\x1b[1;1H-\x1b[3;3H\x1b[7mthree", "three"},
		{"all of it drawn from the top down", "\x1b[7mtitle\x1b[m\r\n  one\r\n  \x1b[7mtwo\x1b[m\r\n\x1b[7m^X\x1b[m quit", ""},
		{"two of them in the last sweep", list + "\x1b[1;1H\x1b[7mtitle\x1b[m\x1b[5;1H\x1b[7m^X\x1b[m quit", ""},
		{"in the same row", list + "\x1b[1;1H\x1b[7mtitle\x1b[m    \x1b[7m^X\x1b[m", ""},
		{"written over since", list + "\x1b[1;9H\x1b[7mNo\x1b[m\x1b[1;9Hno", ""},
		{"moved by what scrolls", "\x1b[7mone\x1b[m\x1b[24;1H\r\n\x1b[2;1H\x1b[7mtwo\x1b[m\x1b[1;1H\x1b[7mthree\x1b[m\x1b[24;1H", "three"},
	} {
		t.Run(c.name, func(t *testing.T) {
			term, _ := write(t, fill+c.in)
			if got := term.Look(); got.Last != c.want {
				t.Errorf("%q\ngot  %q, want %q, of %q", c.in, got.Last, c.want, got.Lines)
			}
		})
	}
}
