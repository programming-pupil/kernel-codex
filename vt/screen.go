package vt

import (
	"bytes"

	"github.com/programming-pupil/kernel-codex/internal/columns"
)

// cell is one place on the screen. A character of two columns is in the first,
// and w is 2; the second has w -1.
type cell struct {
	r     rune // 0: nothing was written there
	w     int8
	look  look
	sweep uint64 // when it was written: Terminal.sweep
	more  string // what goes on top of it: an accent
}

// look is what of the look of a character says something: whether it is there the
// other way round, light on dark, and the color of the ground behind it, 0 for
// the terminal's own.
type look struct {
	ground  uint32
	reverse bool
}

// stacked is how many bytes go on top of one character: no writing takes more.
const stacked = 32

// corners are the characters of the set with lines and corners, from '`' to '~':
// what a program draws a box with (DEC Special Graphics).
var corners = []rune("◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·")

// char writes r at the cursor.
func (t *Terminal) char(r rune) {
	sent := r
	if t.at.lines[t.at.set] && r >= '`' && r <= '~' {
		r = corners[r-'`']
	}
	if r >= 0x7f && r < 0xa0 {
		return
	}
	w := columns.Of(r)
	if w == 0 {
		t.over(r)
		return
	}
	t.last = sent
	if t.at.full || t.at.x+w > t.cols {
		if t.noWrap {
			t.at.x = t.cols - w
		} else {
			t.at.x = 0
			t.down()
		}
		t.at.full = false
	}
	if t.at.y < t.wrote {
		t.sweep++
	}
	t.wrote = t.at.y
	row := t.on.rows[t.at.y]
	if t.insert {
		t.shift(t.at.x, w)
	}
	part(row, t.at.x)
	part(row, t.at.x+w)
	row[t.at.x] = cell{r: r, w: int8(w), look: t.at.look, sweep: t.sweep}
	if w == 2 {
		row[t.at.x+1] = cell{w: -1, look: t.at.look, sweep: t.sweep}
	}
	// In the last column the cursor stays where it is. Only if one more
	// character comes does the row end: so a program can fill the last column,
	// of the last row even, and nothing scrolls.
	if t.at.x += w; t.at.x >= t.cols {
		t.at.x, t.at.full = t.cols-1, true
	}
}

// over puts r on top of the character before the cursor.
func (t *Terminal) over(r rune) {
	x := t.at.x - 1
	if t.at.full {
		x = t.at.x
	}
	row := t.on.rows[t.at.y]
	if x > 0 && row[x].w < 0 {
		x--
	}
	if r >= 0x300 && x >= 0 && row[x].r != 0 && len(row[x].more) < stacked {
		row[x].more += string(r)
	}
}

// part breaks the character of two columns that x is in the middle of, if it is:
// there is no half of one.
func part(row []cell, x int) {
	if x > 0 && x < len(row) && row[x].w < 0 {
		row[x-1] = cell{look: row[x-1].look}
		row[x] = cell{look: row[x].look}
	}
}

// do does what the control character b says.
func (t *Terminal) do(b byte) {
	switch b {
	case '\r':
		t.at.x, t.at.full = 0, false
	case '\n', '\v', '\f':
		t.down()
	case '\b':
		t.at.x, t.at.full = max(t.at.x-1, 0), false
	case '\t':
		t.tab(1)
	case '\x0e':
		t.at.set = 1
	case '\x0f':
		t.at.set = 0
	}
}

func (t *Terminal) tab(n int) {
	t.at.full = false
	for ; n > 0 && t.at.x < t.cols-1; n-- {
		for t.at.x++; t.at.x < t.cols-1 && !t.tabs[t.at.x]; t.at.x++ {
		}
	}
	for ; n < 0 && t.at.x > 0; n++ {
		for t.at.x--; t.at.x > 0 && !t.tabs[t.at.x]; t.at.x-- {
		}
	}
}

// down goes a row down; at the end of the part that scrolls, it scrolls.
func (t *Terminal) down() {
	t.at.full = false
	if t.at.y == t.bottom-1 {
		t.roll(t.top, 1)
	} else if t.at.y < t.rows-1 {
		t.at.y++
	}
}

func (t *Terminal) up() {
	t.at.full = false
	if t.at.y == t.top {
		t.roll(t.top, -1)
	} else if t.at.y > 0 {
		t.at.y--
	}
}

// roll moves the rows from top to the end of the part that scrolls n up, or down
// if it is negative. What leaves is gone; what comes in is blank.
func (t *Terminal) roll(top, n int) {
	rows := t.on.rows[top:t.bottom]
	k := min(max(n, -n), len(rows))
	for range k {
		if n > 0 {
			first := rows[0]
			copy(rows, rows[1:])
			rows[len(rows)-1] = first
			t.blank(first)
		} else {
			last := rows[len(rows)-1]
			copy(rows[1:], rows)
			rows[0] = last
			t.blank(last)
		}
	}
}

// blank clears cells. They keep the ground the program writes on now, as in xterm:
// that is how a bar gets its color to the end.
func (t *Terminal) blank(cells []cell) {
	c := cell{look: look{ground: t.at.look.ground}}
	for i := range cells {
		cells[i] = c
	}
}

// shift moves what is from column x on, on the cursor's row, n to the right, or to
// the left if it is negative.
func (t *Terminal) shift(x, n int) {
	row := t.on.rows[t.at.y]
	part(row, x)
	if n > 0 {
		n = min(n, t.cols-x)
		part(row, t.cols-n)
		copy(row[x+n:], row[x:])
		t.blank(row[x : x+n])
		return
	}
	n = min(-n, t.cols-x)
	part(row, x+n)
	copy(row[x:], row[x+n:])
	t.blank(row[t.cols-n:])
}

// goTo goes to a row and a column, counted from 1.
func (t *Terminal) goTo(row, col int) {
	low, high := 0, t.rows
	if t.origin {
		low, high = t.top, t.bottom
	}
	t.at.y = min(max(low+row-1, low), high-1)
	t.at.x = min(max(col-1, 0), t.cols-1)
	t.at.full = false
}

// numbers are the numbers in the code under way; what is not there is 0. "38:5:1" is
// one of them, with its parts.
func (t *Terminal) numbers() [][]int {
	var ns [][]int
	for p := range bytes.SplitSeq(t.params, []byte(";")) {
		var parts []int
		for q := range bytes.SplitSeq(p, []byte(":")) {
			n := 0
			for _, b := range q {
				if b >= '0' && b <= '9' {
					n = min(10*n+int(b-'0'), 1<<16)
				}
			}
			parts = append(parts, n)
		}
		ns = append(ns, parts)
	}
	return ns
}

// control does what "\x1b[" + params + final says. ECMA-48 and xterm's list of
// control sequences name them; one that is not here changes nothing that can be
// told in text.
func (t *Terminal) control(final byte) {
	private := byte(0)
	if len(t.params) > 0 && t.params[0] >= '<' {
		private, t.params = t.params[0], t.params[1:]
	}
	between := byte(0)
	if n := len(t.params); n > 0 && t.params[n-1] < '0' {
		between, t.params = t.params[n-1], t.params[:n-1]
	}
	ns := t.numbers()
	arg := func(i int) int {
		if i < len(ns) {
			return ns[i][0]
		}
		return 0
	}
	n := arg(0)
	if private != 0 || between != 0 {
		t.private(private, between, final, ns)
		return
	}
	times := max(n, 1)
	at := &t.at
	switch final {
	case 'A', 'F':
		low := 0
		if at.y >= t.top {
			low = t.top
		}
		at.y, at.full = max(at.y-times, low), false
	case 'B', 'e', 'E':
		high := t.rows
		if at.y < t.bottom {
			high = t.bottom
		}
		at.y, at.full = min(at.y+times, high-1), false
	case 'C', 'a':
		at.x, at.full = min(at.x+times, t.cols-1), false
	case 'D':
		at.x, at.full = max(at.x-times, 0), false
	case 'G', '`':
		at.x, at.full = min(times, t.cols)-1, false
	case 'd':
		t.goTo(times, at.x+1)
	case 'H', 'f':
		t.goTo(times, max(arg(1), 1))
	case 'I':
		t.tab(times)
	case 'Z':
		t.tab(-times)
	case 'J':
		t.erase(n)
	case 'K':
		t.eraseRow(n)
	case 'X':
		row := t.on.rows[at.y]
		end := min(at.x+times, t.cols)
		part(row, at.x)
		part(row, end)
		t.blank(row[at.x:end])
		at.full = false
	case '@':
		t.shift(at.x, times)
		at.full = false
	case 'P':
		t.shift(at.x, -times)
		at.full = false
	case 'L', 'M':
		if at.y < t.top || at.y >= t.bottom {
			break
		}
		if final == 'L' {
			times = -times
		}
		t.roll(at.y, times)
		at.x, at.full = 0, false
	case 'S':
		t.roll(t.top, times)
	case 'T':
		if len(ns) == 1 { // with five numbers it is about the mouse
			t.roll(t.top, -times)
		}
	case 'b':
		for range min(times, t.rows*t.cols) {
			if t.last != 0 {
				t.char(t.last)
			}
		}
	case 'r':
		top, bottom := times-1, arg(1)
		if bottom == 0 || bottom > t.rows {
			bottom = t.rows
		}
		if top < bottom-1 {
			t.top, t.bottom = top, bottom
			t.goTo(1, 1)
		}
	case 'g':
		switch n {
		case 0:
			t.tabs[at.x] = false
		case 3:
			clear(t.tabs)
		}
	case 'h', 'l':
		if n == 4 {
			t.insert = final == 'h'
		}
	case 'm':
		t.colors(ns)
	case 's':
		t.keep()
	case 'u':
		t.back()
	case 'n', 'c', 't':
		t.asked(private, between, final, n)
	}
	if final == 'E' || final == 'F' {
		at.x = 0
	}
}

// private is control for the codes that are a terminal's own.
func (t *Terminal) private(private, between, final byte, ns [][]int) {
	switch {
	case private == 0 && between == '!' && final == 'p':
		t.soft()
		return
	case private != '?' || between != 0 || final != 'h' && final != 'l':
		t.asked(private, between, final, ns[0][0])
		return
	}
	on := final == 'h'
	for _, n := range ns {
		switch n[0] {
		case 1:
			t.appKeys = on
		case 6:
			t.origin = on
			t.goTo(1, 1)
		case 7:
			t.noWrap = !on
		case 25:
			t.hidden = !on
		case 47, 1047, 1049:
			t.turn(on, n[0])
		case 1048:
			if on {
				t.keep()
			} else {
				t.back()
			}
		case 2026:
			t.painting = on
		}
	}
}

// turn turns to the other screen, or back to the main one, by the mode n, as xterm
// does: 1049 also keeps the cursor and clears the other screen, even if it is on
// already, when one program that fills the screen has started another; and gives the
// cursor back.
func (t *Terminal) turn(alt bool, n int) {
	if !alt {
		if t.Full() {
			t.on, t.painting = &t.main, false
		}
		if n == 1049 {
			t.back()
		}
		return
	}
	if n == 1049 {
		t.keep()
	}
	was := t.Full()
	if t.on = &t.alt; t.alt.rows == nil {
		t.alt.fill(t.rows, t.cols)
	}
	if n == 1049 || n == 1047 && !was {
		for _, row := range t.alt.rows {
			t.blank(row)
		}
	}
}

func (t *Terminal) keep() {
	t.on.kept = t.at
	t.on.kept.origin = t.origin
}

func (t *Terminal) back() {
	t.at = t.on.kept
	t.origin, t.at.origin = t.at.origin, false
}

// erase clears the screen: from the cursor on, up to it, or all of it.
func (t *Terminal) erase(which int) {
	switch which {
	case 0:
		t.eraseRow(0)
		for _, row := range t.on.rows[t.at.y+1:] {
			t.blank(row)
		}
	case 1:
		t.eraseRow(1)
		for _, row := range t.on.rows[:t.at.y] {
			t.blank(row)
		}
	case 2:
		for _, row := range t.on.rows {
			t.blank(row)
		}
	}
}

func (t *Terminal) eraseRow(which int) {
	row := t.on.rows[t.at.y]
	from, to := t.at.x, t.cols
	switch which {
	case 0:
	case 1:
		from, to = 0, t.at.x+1
	case 2:
		from = 0
	default:
		return
	}
	part(row, from)
	part(row, to)
	t.blank(row[from:to])
	t.at.full = false
}

// colors does "m", of which only what a look has is kept.
func (t *Terminal) colors(ns [][]int) {
	l := &t.at.look
	for i := 0; i < len(ns); i++ {
		switch n := ns[i][0]; {
		case n == 0:
			*l = look{}
		case n == 7:
			l.reverse = true
		case n == 27:
			l.reverse = false
		case n >= 40 && n <= 47:
			l.ground = uint32(n - 40 + 1)
		case n >= 100 && n <= 107:
			l.ground = uint32(n - 100 + 9)
		case n == 49:
			l.ground = 0
		case n == 38 || n == 48:
			c, skip := color(ns[i:])
			if n == 48 && c != 0 {
				l.ground = c
			}
			i += skip
		}
	}
}

// color is the color that ns begins with, "48;5;1", "48:5:1" or "48;2;9;9;9", and
// how many more of the numbers it takes. 0: it is none.
func color(ns [][]int) (c uint32, skip int) {
	parts, skip := ns[0][1:], 0
	if len(parts) == 0 {
		for _, n := range ns[1:] {
			parts = append(parts, n[0])
		}
		switch {
		case len(parts) == 0:
			return 0, 0
		case parts[0] == 5:
			skip = min(2, len(parts))
		case parts[0] == 2:
			skip = min(4, len(parts))
		}
		parts = parts[:skip]
	}
	switch {
	case len(parts) >= 2 && parts[0] == 5:
		return uint32(parts[1]&0xff) + 1, skip
	case len(parts) >= 4 && parts[0] == 2:
		rgb := parts[len(parts)-3:]
		return 1<<24 | uint32(rgb[0]&0xff)<<16 | uint32(rgb[1]&0xff)<<8 | uint32(rgb[2]&0xff), skip
	}
	return 0, skip
}

// short does what ESC + b says.
func (t *Terminal) short(b byte) {
	switch b {
	case '7':
		t.keep()
	case '8':
		t.back()
	case 'D':
		t.down()
	case 'E':
		t.at.x = 0
		t.down()
	case 'M':
		t.up()
	case 'H':
		t.tabs[t.at.x] = true
	case 'c':
		t.reset() // the main screen, too, as in xterm
	}
}

// charset does what "\x1b(" + b and the like say: which characters come next.
func (t *Terminal) charset(b byte) {
	switch t.params[0] {
	case '(':
		t.at.lines[0] = b == '0'
	case ')':
		t.at.lines[1] = b == '0'
	case '#':
		if b == '8' { // all E, to set up the tube by
			for y, row := range t.on.rows {
				for x := range row {
					t.on.rows[y][x] = cell{r: 'E', w: 1}
				}
			}
			t.top, t.bottom = 0, t.rows
			t.goTo(1, 1)
		}
	}
}
