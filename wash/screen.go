package wash

import (
	"bytes"
	"unicode/utf8"
)

const (
	// height is how many lines can still be drawn over: a program that shows
	// several bars at once goes up as many lines as it has bars. It is as many
	// as the terminals of commands have (unifiedexec.ExecTTY): a line that has
	// left the screen at the top is out of reach there too.
	height = 24
	// long is how long a line may be, in bytes and in columns, to be drawn over,
	// and to be known again (runs). A longer one, a bundle of JavaScript, goes
	// on as it comes, and is not held.
	long = 8 << 10
)

// screen is the last lines of an output, as a terminal would show them, but that
// it is as wide as any line: nothing is folded. A line that can not be drawn over
// any more goes on to lines.
//
// It is not all of a terminal. It knows what moves within a few lines: back to
// the start, one to the left, up, down, to a column; and what wipes a line, or
// all from here on. A code that goes anywhere else, to the third line from the
// top, or clears the screen, starts a new line (leave): so nothing that was
// there to be seen is lost, or runs into something else. A program that fills
// the screen, an editor, makes a heap of pieces that way; that is not for a
// machine of lines.
type screen struct {
	rows  []*row // the last lines, height at most, never none
	y     int    // the cursor: on which of them,
	x     int    // and in which column,
	tail  bool   // or behind the last character of a plain row
	half  []byte // the start of a character
	lines *runs
	spare []*row
	color bool // there was some, since somebody asked
	open  *row // the one whose text is the last that was written out, with no end
}

// row is a line.
type row struct {
	text  []byte // what is on it, while nobody has gone back on it
	cells []cell // or else, by column
	drawn bool   // by column
	end   string // "\n", "\r\n", or "" if it is not done

	// What of it was written out (flush), and how many columns that takes; and
	// whether anybody wrote on these since.
	told     bool
	was      []byte
	wasEnd   bool
	wasCols  int
	redrawn  bool
	overlong bool // it is longer than long, and all of it so far is gone
}

func (s *screen) init(lines *runs) {
	s.lines = lines
	s.rows, s.y, s.x, s.tail = append(s.rows[:0], s.fresh()), 0, 0, true
}

func (s *screen) fresh() *row {
	if n := len(s.spare); n > 0 {
		r := s.spare[n-1]
		s.spare = s.spare[:n-1]
		*r = row{text: r.text[:0], cells: r.cells[:0], was: r.was[:0]}
		return r
	}
	return &row{}
}

// put writes text at the cursor.
func (s *screen) put(p []byte) {
	if len(s.half) > 0 {
		p = append(s.half, p...)
		s.half = nil
	}
	if k := cutOff(p); k > 0 {
		s.half = bytes.Clone(p[len(p)-k:])
		p = p[:len(p)-k]
	}
	s.write(p)
}

// cutOff is how many bytes at the end of p are the start of a character that is
// not all there.
func cutOff(p []byte) int {
	for k := 1; k < utf8.UTFMax && k <= len(p); k++ {
		if b := p[len(p)-k:]; utf8.RuneStart(b[0]) {
			if utf8.FullRune(b) {
				return 0
			}
			return k
		}
	}
	return 0
}

// over says that something else than text comes next: half a character is no
// character then, and stands for itself.
func (s *screen) over() {
	if p := s.half; len(p) > 0 {
		s.half = nil
		s.write(p)
	}
}

func (s *screen) write(p []byte) {
	for len(p) > 0 {
		r := s.rows[s.y]
		if !s.tail {
			n := 0
			if !r.overlong {
				n = s.draw(r, p)
			}
			if p = p[n:]; len(p) > 0 { // too long to be drawn on
				s.leave()
			}
			continue
		}
		if r.overlong {
			s.lines.piece(p)
			return
		}
		n := min(len(p), long-len(r.text))
		r.text = append(r.text, p[:n]...)
		if p = p[n:]; len(p) > 0 {
			s.tooLong()
		}
	}
}

// tooLong lets go of the line the cursor is at the end of. It is the last one,
// or was gone back to; those below it then have to go first.
func (s *screen) tooLong() {
	if s.y < len(s.rows)-1 {
		s.leave()
		return
	}
	r := s.rows[s.y]
	for _, above := range s.rows[:s.y] {
		s.emit(above)
	}
	s.spare = append(s.spare, s.rows[:s.y]...)
	s.rows, s.y = append(s.rows[:0], r), 0
	s.emit(r)
	s.remember(r)
	r.overlong = true
}

// newline ends the line, with end, and goes to the start of the next.
func (s *screen) newline(end string) {
	if r := s.rows[s.y]; r.end == "" {
		r.end = end
	}
	s.x = 0
	if s.y++; s.y < len(s.rows) {
		s.settle()
		return
	}
	if len(s.rows) == height {
		s.emit(s.rows[0])
		s.spare = append(s.spare, s.rows[0])
		s.rows = append(s.rows[:0], s.rows[1:]...)
		s.y--
	}
	s.rows = append(s.rows, s.fresh())
	s.tail = true
}

// settle notes where the cursor is after it moved to another line.
func (s *screen) settle() {
	r := s.rows[s.y]
	s.tail = !r.drawn && !r.overlong && len(r.text) == 0 && s.x == 0
}

// column goes over to columns: it makes x right, whatever tail says. If the
// line can not be gone back on, it starts a new one, and says false.
func (s *screen) column() bool {
	r := s.rows[s.y]
	if r.overlong {
		s.leave()
		return false
	}
	if s.tail {
		r.byColumn()
		s.x, s.tail = len(r.cells), false
	}
	return true
}

func (s *screen) home() {
	if s.tail && len(s.rows[s.y].text) == 0 && !s.rows[s.y].overlong {
		return
	}
	if s.column() {
		s.x = 0
	}
}

func (s *screen) left(n int) {
	if s.column() {
		s.x = max(s.x-n, 0)
	}
}

// lines n further down, or up if it is negative. Down there may be nothing yet.
func (s *screen) down(n int) {
	if !s.column() {
		return
	}
	s.y = min(max(s.y+n, 0), height-1)
	for s.y >= len(s.rows) {
		if r := s.rows[len(s.rows)-1]; r.end == "" {
			r.end = "\n"
		}
		s.rows = append(s.rows, s.fresh())
	}
	s.settle()
}

// wipe clears the line: from the cursor on, up to it, or all of it. The cursor
// stays.
func (s *screen) wipe(which int) {
	if s.tail && which == 0 && !s.rows[s.y].overlong {
		return // at the end of it. grep does so after every word it colors
	}
	if !s.column() {
		return
	}
	r := s.rows[s.y]
	r.byColumn()
	from, to := s.x, len(r.cells)
	switch which {
	case 1:
		from, to = 0, min(s.x+1, len(r.cells))
	case 2:
		from = 0
	}
	if from >= to {
		return
	}
	r.touch(from)
	r.split(from)
	r.split(to)
	if to == len(r.cells) {
		r.cells = r.cells[:from]
		return
	}
	for i := from; i < to; i++ {
		r.cells[i] = blank
	}
}

// wipeBelow clears all from the cursor on, and the lines below.
func (s *screen) wipeBelow() {
	s.wipe(0)
	if below := s.rows[s.y+1:]; len(below) > 0 {
		s.spare = append(s.spare, below...)
		s.rows = s.rows[:s.y+1]
		s.rows[s.y].end = ""
	}
}

// leave lets go of all lines, and starts a new one.
func (s *screen) leave() {
	last := s.rows[len(s.rows)-1]
	if last.end == "" && (last.overlong || len(last.look()) > 0 || last.told && len(last.was) > 0) {
		last.end = "\n"
	}
	for _, r := range s.rows {
		s.emit(r)
	}
	s.spare = append(s.spare, s.rows...)
	s.init(s.lines)
}

// flush writes all lines out as they look now, and keeps them.
func (s *screen) flush() {
	for _, r := range s.rows {
		s.emit(r)
		s.remember(r)
	}
	s.lines.settle()
}

// emit writes out what is new of r: what was added to it, if that can stand
// right behind what was written of it last, or all of it. It can not, if it was
// drawn anew; nor if its end was written, or another line since: it would run
// into that.
func (s *screen) emit(r *row) {
	if r.overlong {
		if r.end != "" && !r.wasEnd {
			s.lines.piece([]byte(r.end))
		}
		return
	}
	t := r.look()
	same := r.told && bytes.Equal(t, r.was)
	if same && (r.wasEnd || r.end == "") {
		return
	}
	switch {
	case r.told && (same || !r.redrawn) && s.open == r:
		s.lines.piece(t[len(r.was):])
		s.lines.piece([]byte(r.end))
	case r.end == "":
		s.lines.piece(t)
	default:
		s.lines.line(t, r.end)
	}
	if s.open = nil; r.end == "" {
		s.open = r
	}
}

// remember notes that r was written out.
func (s *screen) remember(r *row) {
	t := r.look()
	if len(t) == 0 && r.end == "" && !r.told {
		return
	}
	same := r.told && bytes.Equal(t, r.was)
	r.wasEnd = same && r.wasEnd || r.end != "" // its end may be wiped, but was read
	r.told, r.was, r.redrawn = true, append(r.was[:0], t...), false
	r.wasCols = len(r.cells)
}

// control does what the code "\x1b[" + params + final says, as far as it is to
// be done here. ECMA-48 and xterm's list of control sequences name them.
func (s *screen) control(params []byte, final byte) {
	if bytes.ContainsFunc(params, func(r rune) bool { return r < '0' }) { // "\x1b[2 q": others, with the same letters
		return
	}
	if len(params) > 0 && params[0] >= '<' && params[0] <= '?' { // a terminal's own: it hides the cursor, say
		if final == 'h' || final == 'l' {
			for p := range bytes.SplitSeq(params[1:], []byte(";")) {
				switch string(p) {
				case "47", "1047", "1049": // the other screen, that of an editor
					s.leave()
					return
				}
			}
		}
		return
	}
	n := number(params)
	times := max(n, 1)
	switch final {
	case 'A':
		s.down(-times)
	case 'B':
		s.down(times)
	case 'C':
		s.left(-times)
	case 'D':
		s.left(times)
	case 'E', 'F':
		if final == 'F' {
			times = -times
		}
		s.down(times)
		s.x = 0
		s.settle()
	case 'G', '`':
		if s.column() {
			s.x = times - 1
		}
	case 'K':
		s.wipe(n)
	case 'J':
		if n == 0 {
			s.wipeBelow()
		} else {
			s.leave()
		}
	case 'H', 'f', 'd', 'e', 'a', 'I', 'Z', // to a place on the screen
		'L', 'M', 'S', 'T', 'r', // lines come in, or roll
		'P', '@', 'X', 'b', // characters do
		'u': // back to where it was
		s.leave()
	case 'm':
		s.color = s.color || colors(params)
	}
	// The others change how it looks, or ask the terminal something.
}

// colors says whether the codes in params, those of "m", give what comes next a
// color, or the ground behind it. Bold and the like do not, nor does the end of
// all that.
func colors(params []byte) bool {
	for p := range bytes.SplitSeq(params, []byte(";")) {
		if n := number(p); n >= 30 && n <= 38 || n >= 40 && n <= 48 || n >= 90 && n <= 97 || n >= 100 && n <= 107 {
			return true
		}
	}
	return false
}

// escape does what the code ESC + b says.
func (s *screen) escape(b byte) {
	switch b {
	case '8', 'D', 'E', 'M', 'c': // back to where it was; down, down, up; all anew
		s.leave()
	}
}

// number is the first number in params, 0 if there is none.
func number(params []byte) int {
	n := 0
	for _, b := range params {
		if b < '0' || b > '9' {
			break
		}
		if n = 10*n + int(b-'0'); n > long {
			return long
		}
	}
	return n
}
