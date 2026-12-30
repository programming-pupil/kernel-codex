package wash

import (
	"unicode"
	"unicode/utf8"
)

// cell is a column of a line that is drawn on. A character of two columns has
// its place in the first, and w is 2; the second has w 0. So has a tab, whose w is
// as many as it skips.
type cell struct {
	r    rune   // the character, or 0x110000 and up: a byte that is none
	w    int8   // how many columns it takes
	more string // what goes on top of it: an accent
}

var blank = cell{r: ' ', w: 1}

const noRune = utf8.MaxRune + 1

const tabStop = 8

// stacked is how many bytes go on top of one character. No writing takes that
// many; a file of zeros would put a megabyte there, and each one takes longer to
// put down than the last. The next stands on its own, and so the line gets long.
const stacked = 32

// byColumn makes the cells of r out of its text.
func (r *row) byColumn() {
	if r.drawn {
		return
	}
	r.drawn, r.cells = true, r.cells[:0]
	was := len(r.was)
	for t := r.text; len(t) > 0; {
		ch, n := utf8.DecodeRune(t)
		if ch == utf8.RuneError && n == 1 {
			ch = noRune + rune(t[0])
		}
		r.set(len(r.cells), ch)
		t = t[n:]
		if len(r.text)-len(t) == was {
			r.wasCols = len(r.cells)
		}
	}
	r.text = r.text[:0]
}

// look is what is on the line.
func (r *row) look() []byte {
	if !r.drawn {
		return r.text
	}
	b := r.text[:0]
	for _, c := range r.cells {
		if c.w == 0 {
			continue
		}
		if c.r >= noRune {
			b = append(b, byte(c.r-noRune))
		} else {
			b = utf8.AppendRune(b, c.r)
		}
		b = append(b, c.more...)
	}
	r.text = b
	return b
}

// draw writes p at the cursor, over what is there, and is how much of it: all,
// unless the line gets too long.
func (s *screen) draw(r *row, p []byte) int {
	r.byColumn()
	for i := 0; i < len(p); {
		if s.x >= long {
			return i
		}
		if b := p[i]; b >= ' ' && b < utf8.RuneSelf-1 && s.x < len(r.cells) && r.cells[s.x].w == 1 && !r.within(s.x+1) {
			r.touch(s.x) // the most common by far
			r.cells[s.x] = cell{r: rune(b), w: 1}
			s.x++
			i++
			continue
		}
		ch, n := utf8.DecodeRune(p[i:])
		if ch == utf8.RuneError && n == 1 {
			ch = noRune + rune(p[i])
		}
		if ch == '\t' && s.x < len(r.cells) { // over what is there it only moves
			s.x += tabStop - s.x%tabStop
		} else {
			s.x = r.set(s.x, ch)
		}
		i += n
	}
	return len(p)
}

// set writes ch in column x, and returns the column after it.
func (r *row) set(x int, ch rune) int {
	w := width(ch)
	if ch == '\t' {
		w = tabStop - x%tabStop
	}
	if w == 0 {
		at := min(x, len(r.cells)) - 1
		for at > 0 && r.cells[at].w == 0 {
			at--
		}
		if at >= 0 && x <= len(r.cells) && len(r.cells[at].more) < stacked {
			r.touch(at)
			r.cells[at].more += string(ch)
			return x
		}
		w = 1 // on nothing
	}
	r.touch(x)
	for len(r.cells) < x {
		r.cells = append(r.cells, blank)
	}
	r.split(x)
	r.split(x + w)
	for i := range w {
		c := cell{}
		if i == 0 {
			c = cell{r: ch, w: int8(w)}
		}
		if x+i < len(r.cells) {
			r.cells[x+i] = c
		} else {
			r.cells = append(r.cells, c)
		}
	}
	return x + w
}

// within says whether x is in the middle of a character.
func (r *row) within(x int) bool { return x < len(r.cells) && r.cells[x].w == 0 }

// split breaks the character that x is in the middle of, if it is: half of one
// is not shown, and leaves blanks.
func (r *row) split(x int) {
	if !r.within(x) {
		return
	}
	at := x
	for r.cells[at].w == 0 {
		at--
	}
	for i, w := at, int(r.cells[at].w); i < at+w; i++ {
		r.cells[i] = blank
	}
}

// touch notes that column x is written on.
func (r *row) touch(x int) {
	if r.told && x < r.wasCols {
		r.redrawn = true
	}
}

// width is how many columns a terminal gives r: two if it is Chinese, say, or a
// picture, none if it goes on top of the one before.
func width(r rune) int {
	switch {
	case r < 0x300:
		if r < ' ' || r == 0x7f {
			return 0
		}
		return 1
	case r >= noRune:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf), r >= 0x1160 && r <= 0x11ff:
		return 0
	case r >= 0x1100 && unicode.Is(wide, r):
		return 2
	}
	return 1
}
