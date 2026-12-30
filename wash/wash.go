// Package wash makes of what a command wrote what a person would have seen of
// it in the end. Lesson 93 starts it.
//
// A command writes for a screen. A download of a minute draws its progress a
// thousand times over, each time on top of the last, and a carriage return is
// all there is between two of them: whoever watches sees one line, whoever
// reads the bytes, three megabytes of it. Lesson 91 cuts what is too long, by
// its length alone, and of such an output it keeps the progress and drops what
// came in between.
//
// So the output is washed before it is cut. What may go is what costs the
// reader nothing:
//
//   - what is not to be seen: what was written over, titles, links (screen);
//   - what is to be seen, but is the same line again, fifty times and more. It
//     is there once, and after it how many times (runs), and that is enough to
//     write all of it out again.
//
// Colors go too, and those are to be seen: the model is told so (InColor).
//
// What takes knowing the command stays: which tests of a run matter is not for
// this package to say.
//
// Text with none of that in it comes out as it went in, to the byte: line ends,
// tabs, spaces at the end of a line. The model writes its patches by what it has
// read of a file.
//
// Codex washes nothing the model reads. Its terminal interface does what screen
// does since after v0.172, for one line at a time and for the user alone (PR
// 63278).
package wash

import (
	"bytes"
	"io"
)

// Washer washes what is written to it, in pieces of any size, and writes what is
// left to another writer. How the pieces are cut makes no difference: a code, a
// character or a "\r\n" may be cut in two.
//
// What it holds back is little, whatever comes: the last lines, as long as they
// can still be drawn over (height of them, long bytes each).
type Washer struct {
	screen screen
	state  state
	code   []byte // the code under way, from its ESC on, as far as it is kept
}

// New returns a Washer that writes to out, whose errors nobody hears of: it is a
// buffer.
func New(out io.Writer) *Washer {
	w := &Washer{}
	w.screen.init(&runs{out: out})
	return w
}

// String is s washed.
func String(s string) string {
	var b bytes.Buffer
	w := New(&b)
	_, _ = io.WriteString(w, s)
	w.Close()
	return b.String()
}

// state is what the bytes that come next belong to.
type state int

const (
	text   state = iota
	cr           // a "\r" came: the end of a line, if a "\n" follows
	escape       // an ESC came
	csi          // "\x1b[": a code that ends in a letter
	str          // "\x1b]" and the like: a code that ends in BEL, or in ST, "\x1b\\"
	strEnd       // in one of these, an ESC came
)

const (
	esc = '\x1b'
	bel = '\a'
	// The longest codes there are. A title or a link is a line at most. What is
	// longer is a picture, in letters: it goes, all of it, and is not kept.
	longestCSI = 64
	longestStr = 4 << 10
)

// Write never fails.
func (w *Washer) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if w.state == text {
			if k := plain(p); k > 0 {
				w.screen.put(p[:k])
				p = p[k:]
				continue
			}
		}
		if w.step(p[0]) {
			p = p[1:]
		}
	}
	return n, nil
}

// plain is how many bytes at the start of p are text.
func plain(p []byte) int {
	for i, b := range p {
		if b <= esc && (b == '\n' || b == '\r' || b == '\b' || b == esc || b == bel) {
			return i
		}
	}
	return len(p)
}

// step takes b, which is not text, or comes in the middle of a code. If it says
// false, b does not belong to what came before it, and is to be looked at again.
//
// A control character that is not among these stays in the text: a file may have
// one, a form feed between two parts of it, and find -print0 a zero after each
// name.
func (w *Washer) step(b byte) bool {
	switch w.state {
	case text:
		w.screen.over()
		switch b {
		case '\n':
			w.screen.newline("\n")
		case '\r':
			w.state = cr
		case '\b':
			w.screen.left(1)
		case esc:
			w.begin()
		}
	case cr:
		w.state = text
		if b != '\n' { // another "\r", say: a terminal makes "\r\r\n" of a file's "\r\n"
			w.screen.home()
			return false
		}
		w.screen.newline("\r\n")
	case escape:
		first := len(w.code) == 1
		switch {
		case first && b == '[':
			w.keep(b, csi)
		case first && (b == ']' || b == 'P' || b == '_' || b == '^' || b == 'X'):
			w.keep(b, str)
		case b >= ' ' && b < '0' && len(w.code) < longestCSI: // "\x1b(B": more to come
			w.keep(b, escape)
		case b >= '0' && b <= '~':
			w.state = text
			if first {
				w.screen.escape(b)
			}
		default:
			return w.unread()
		}
	case csi:
		switch {
		case b >= ' ' && b < '@' && len(w.code) < longestCSI:
			w.keep(b, csi)
		case b >= '@' && b <= '~':
			w.state = text
			w.screen.control(w.code[2:], b)
		default:
			return w.unread()
		}
	case str:
		switch b {
		case bel:
			w.state = text
		case esc:
			w.state = strEnd
		case '\n': // it has no end, then, and what looked like it is text
			return w.unread()
		default:
			if len(w.code) <= longestStr {
				w.code = append(w.code, b)
			}
		}
	case strEnd:
		if b == '\\' {
			w.state = text
			break
		}
		w.unread()
		for !w.step(esc) {
		}
		return false
	}
	return true
}

// begin begins a code.
func (w *Washer) begin() { w.code, w.state = append(w.code[:0], esc), escape }

func (w *Washer) keep(b byte, s state) { w.code, w.state = append(w.code, b), s }

// unread gives back what came since the ESC, for it was no code: all there is
// to be seen of it. Of a picture's, nothing is.
func (w *Washer) unread() bool {
	w.state = text
	if len(w.code) <= longestStr {
		_, _ = w.Write(bytes.Clone(w.code[1:])) // there is no ESC in it
	}
	return false
}

// Flush writes out all that came so far, as it looks now, for somebody reads it
// now. A line may not be done: "45%". What comes later goes on from there, and
// what is written out then is what is new: what was added to the line, or all of
// it, if it was drawn anew.
//
// A code or a character of which only the start came stays, till the rest does.
func (w *Washer) Flush() { w.screen.flush() }

// InColor is for the end of an output that was in color, if the model is to read
// it: what Colored says.
//
// Color is not like what was drawn over: whoever watches sees it. Mostly it says
// nothing that the words do not. But where a list has the services that are down
// in red, and only that says so, gpt-6-luna read the list without its colors and
// made something up, both times: all are down, all are well. Told that "Colors are
// left out" it did no better, twice, and once more in other words. Told how to see
// them, it went and looked, five times of five; and where the colors said nothing,
// it did not, four of four.
const InColor = "[kcodex: this was in color, which is left out here. If a color says something, | cat -v shows the codes]"

// Colored says whether there was color in what was written out since it was last
// asked. A program that keeps to NO_COLOR has none.
func (w *Washer) Colored() bool {
	c := w.screen.color
	w.screen.color = false
	return c
}

// Close is Flush when no more comes.
func (w *Washer) Close() {
	switch w.state {
	case escape, csi, str, strEnd:
		w.unread()
	}
	w.state = text // a "\r" at the very end is nothing to be seen
	w.screen.over()
	w.screen.flush()
}
