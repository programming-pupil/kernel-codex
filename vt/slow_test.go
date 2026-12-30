package vt_test

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// A terminal, the way one would explain it on squared paper: everything that is
// written at once, taken apart by one regular expression, a string to a square, and
// each change made on a new copy of the rows. The Terminal has to come to the same,
// whatever is written to it, in whatever pieces.

var token = regexp.MustCompile(`(?s)` +
	"\x1b\\[[\x20-\x3f]{0,62}[\x40-\x7e]|" + // a code with letters
	"\x1b[\\]P_^X][^\x07\x1b\n]*(?:\x07|\x1b\\\\)|" + // a title, a link
	"\x1b(?:[\x20-\x2f]{1,62}[\x30-\x7e]|[\x30-\x4fQ-WYZ\\\\`-\x7e])|" + // a short one
	".")

type square struct {
	c       string // "": the second half of what is in the square before; never: nothing was written
	reverse bool
	ground  string // the numbers of its color
}

const never = "\x00"

type paper [][]square

type pen struct {
	y, x    int
	over    bool // past the last column
	reverse bool
	ground  string
	lines   [2]bool
	shift   int
	origin  bool
}

type desk struct {
	pages     [2]paper
	kept      [2]pen
	on        int // 1: the other screen
	pen       pen
	top, last int // the rows that scroll, both of them with
	stops     map[int]bool
	insert    bool
	noWrap    bool
	hidden    bool
	before    string // the last character
	passed    strings.Builder
}

const high, wide = 24, 80

func blankRow(ground string) []square {
	r := make([]square, wide)
	for i := range r {
		r[i] = square{c: never, ground: ground}
	}
	return r
}

func blankPaper(ground string) paper {
	var p paper
	for range high {
		p = append(p, blankRow(ground))
	}
	return p
}

func newDesk() *desk {
	d := &desk{pages: [2]paper{blankPaper(""), blankPaper("")}, last: high - 1, stops: map[int]bool{}}
	for x := 0; x < wide; x += 8 {
		d.stops[x] = true
	}
	return d
}

// whole makes blanks of the halves of characters whose other half is gone.
func whole(r []square) []square {
	r = slices.Clone(r)
	for x := range r {
		two := columns(r[x].c) == 2
		if two && (x+1 == wide || r[x+1].c != "") || r[x].c == "" && (x == 0 || columns(r[x-1].c) != 2) {
			r[x].c = never
		}
	}
	return r
}

func columns(c string) int {
	if c == "" {
		return 0
	}
	switch r := []rune(c)[0]; {
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r >= 0x2e80 && r < 0xa4d0 && r != 0x303f || r >= 0xac00 && r < 0xd7a4 || r >= 0x1f300 && r < 0x1fb00 || r >= 0xff01 && r <= 0xff60:
		return 2
	}
	return 1
}

func (d *desk) row() []square { return d.pages[d.on][d.pen.y] }

func (d *desk) set(r []square) { d.pages[d.on][d.pen.y] = whole(r) }

// scroll moves the rows from to last n up.
func (d *desk) scroll(from, n int) {
	p := d.pages[d.on]
	var blanks paper
	for range min(max(n, -n), d.last-from+1) {
		blanks = append(blanks, blankRow(d.pen.ground))
	}
	part := p[from : d.last+1]
	if n > 0 {
		part = slices.Concat(part[len(blanks):], blanks)
	} else {
		part = slices.Concat(blanks, part[:len(part)-len(blanks)])
	}
	d.pages[d.on] = slices.Concat(p[:from], part, p[d.last+1:])
}

func (d *desk) lower() {
	if d.pen.y == d.last {
		d.scroll(d.top, 1)
	} else {
		d.pen.y = min(d.pen.y+1, high-1)
	}
	d.pen.over = false
}

func (d *desk) char(c string) {
	sent := c
	const from = "`abcdefghijklmnopqrstuvwxyz{|}~"
	to := []rune("◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·")
	if i := strings.Index(from, c); i >= 0 && d.pen.lines[d.pen.shift] {
		c = string(to[i])
	}
	n := columns(c)
	if n == 0 {
		x := d.pen.x - 1
		if d.pen.over {
			x = d.pen.x
		}
		r := slices.Clone(d.row())
		if x > 0 && r[x].c == "" {
			x--
		}
		if x >= 0 && r[x].c != never && len(r[x].c)-len(string([]rune(r[x].c)[:1])) < 32 {
			r[x].c += c
		}
		d.pages[d.on][d.pen.y] = r
		return
	}
	d.before = sent
	if d.pen.over || d.pen.x+n > wide {
		if d.noWrap {
			d.pen.x = wide - n
		} else {
			d.pen.x = 0
			d.lower()
		}
		d.pen.over = false
	}
	r := slices.Clone(d.row())
	x := d.pen.x
	put := []square{{c, d.pen.reverse, d.pen.ground}, {"", d.pen.reverse, d.pen.ground}}[:n]
	if d.insert {
		// what is parted by it is so before it moves
		left, right := whole(slices.Concat(r[:x], blankRow("")[x:])), r[x:]
		if right[0].c == "" {
			right = slices.Clone(right)
			right[0].c = never
		}
		r = slices.Concat(left[:x], put, right)[:wide]
	} else {
		r = slices.Concat(r[:x], put, r[x+n:])
	}
	d.set(r)
	if d.pen.x += n; d.pen.x >= wide {
		d.pen.x, d.pen.over = wide-1, true
	}
}

func (d *desk) wipe(from, to int) {
	r := d.row()
	d.set(slices.Concat(r[:from], blankRow(d.pen.ground)[from:to], r[to:]))
}

func (d *desk) move(y, x int) {
	top, last := 0, high-1
	if d.pen.origin {
		y, top, last = y+d.top, d.top, d.last
	}
	d.pen.y, d.pen.x, d.pen.over = min(max(y, top), last), min(max(x, 0), wide-1), false
}

func (d *desk) stop(n int) {
	d.pen.over = false
	for ; n != 0 && d.pen.x >= 0 && d.pen.x < wide; n -= max(-1, min(1, n)) {
		step := max(-1, min(1, n))
		for d.pen.x += step; d.pen.x > 0 && d.pen.x < wide && !d.stops[d.pen.x]; d.pen.x += step {
		}
	}
	d.pen.x = min(max(d.pen.x, 0), wide-1)
}

func (d *desk) mode(n int, on bool) {
	switch n {
	case 6:
		d.pen.origin = on
		d.move(0, 0)
	case 7:
		d.noWrap = !on
	case 25:
		d.hidden = !on
	case 1048:
		if on {
			d.kept[d.on] = d.pen
		} else {
			d.pen = d.kept[d.on]
		}
	case 47, 1047, 1049:
		was := d.on
		if n == 1049 && on {
			d.kept[d.on] = d.pen
		}
		if d.on = 0; on {
			d.on = 1
		}
		if on && (n == 1049 || n == 1047 && was == 0) {
			d.pages[1] = blankPaper(d.pen.ground)
		}
		if n == 1049 && !on {
			d.pen = d.kept[0]
		}
	}
}

func (d *desk) code(c string) {
	params, final := c[2:len(c)-1], c[len(c)-1]
	private := strings.HasPrefix(params, "?")
	params = strings.TrimPrefix(params, "?")
	if params == "!" && final == 'p' {
		d.soft()
		return
	}
	if strings.ContainsAny(params, " !\"#$%&'()*+,-./<=>?") {
		return
	}
	var ns []int
	for _, p := range strings.Split(params, ";") {
		first, _, _ := strings.Cut(p, ":")
		n, _ := strconv.Atoi(first)
		ns = append(ns, n)
	}
	if private {
		for _, n := range ns {
			if final == 'h' || final == 'l' {
				d.mode(n, final == 'h')
			}
		}
		return
	}
	n, second := ns[0], 0
	if len(ns) > 1 {
		second = ns[1]
	}
	times := max(n, 1)
	p := &d.pen
	still := *p
	p.over = false
	switch final {
	case 'A', 'F':
		if p.y >= d.top {
			p.y = max(p.y-times, d.top)
		} else {
			p.y = max(p.y-times, 0)
		}
		if final == 'F' {
			p.x = 0
		}
	case 'B', 'e', 'E':
		if p.y <= d.last {
			p.y = min(p.y+times, d.last)
		} else {
			p.y = min(p.y+times, high-1)
		}
		if final == 'E' {
			p.x = 0
		}
	case 'C', 'a':
		p.x = min(p.x+times, wide-1)
	case 'D':
		p.x = max(p.x-times, 0)
	case 'G', '`':
		p.x = min(times, wide) - 1
	case 'd':
		d.move(times-1, p.x)
	case 'H', 'f':
		d.move(times-1, max(second, 1)-1)
	case 'I':
		d.stop(times)
	case 'Z':
		d.stop(-times)
	case 'J':
		page := d.pages[d.on]
		for y := range page {
			if y > p.y && n == 0 || y < p.y && n == 1 || n == 2 {
				page[y] = blankRow(p.ground)
			}
		}
		if n < 2 {
			d.erase(n)
		} else {
			p.over = still.over
		}
	case 'K':
		if d.erase(n); n > 2 {
			p.over = still.over
		}
	case 'X':
		d.wipe(p.x, min(p.x+times, wide))
	case '@':
		k := min(times, wide-p.x)
		left := whole(slices.Concat(d.row()[:p.x], blankRow("")[p.x:]))
		right := slices.Clone(d.row()[p.x:])
		if right[0].c == "" {
			right[0].c = never
		}
		d.set(slices.Concat(left[:p.x], blankRow(p.ground)[:k], right)[:wide])
	case 'P':
		k := min(times, wide-p.x)
		d.set(slices.Concat(d.row()[:p.x], d.row()[p.x+k:], blankRow(p.ground)[:k]))
	case 'L', 'M':
		if p.y < d.top || p.y > d.last {
			p.over = still.over
			break
		}
		if final == 'L' {
			times = -times
		}
		d.scroll(p.y, times)
		p.x = 0
	case 'S':
		d.scroll(d.top, times)
		p.over = still.over
	case 'T':
		if len(ns) == 1 {
			d.scroll(d.top, -times)
		}
		p.over = still.over
	case 'b':
		p.over = still.over
		for range min(times, high*wide) {
			if d.before != "" {
				d.char(d.before)
			}
		}
	case 'r':
		if second == 0 || second > high {
			second = high
		}
		if times < second {
			d.top, d.last = times-1, second-1
			d.move(0, 0)
		} else {
			p.over = still.over
		}
	case 'g':
		p.over = still.over
		switch n {
		case 0:
			delete(d.stops, p.x)
		case 3:
			clear(d.stops)
		}
	case 'h', 'l':
		p.over = still.over
		if n == 4 {
			d.insert = final == 'h'
		}
	case 'm':
		p.over = still.over
		for _, n := range ns {
			switch {
			case n == 0:
				p.reverse, p.ground = false, ""
			case n == 7 || n == 27:
				p.reverse = n == 7
			case n >= 40 && n <= 47:
				p.ground = strconv.Itoa(n)
			case n == 49:
				p.ground = ""
			}
		}
	case 's':
		p.over = still.over
		d.kept[d.on] = *p
	case 'u':
		*p = d.kept[d.on]
	default:
		p.over = still.over
	}
}

func (d *desk) erase(n int) {
	switch n {
	case 0:
		d.wipe(d.pen.x, wide)
	case 1:
		d.wipe(0, d.pen.x+1)
	case 2:
		d.wipe(0, wide)
	}
}

func (d *desk) soft() {
	d.pen.reverse, d.pen.ground, d.pen.lines, d.pen.shift, d.pen.origin = false, "", [2]bool{}, 0, false
	d.kept[d.on] = pen{}
	d.top, d.last = 0, high-1
	d.insert, d.noWrap, d.hidden = false, false, false
}

func (d *desk) take(c string) {
	switch {
	case strings.HasPrefix(c, "\x1b["):
		d.code(c)
	case len(c) > 1 && c[0] == '\x1b':
		switch c[1:] {
		case "7":
			d.kept[d.on] = d.pen
		case "8":
			d.pen = d.kept[d.on]
		case "D":
			d.lower()
		case "E":
			d.pen.x = 0
			d.lower()
		case "M":
			if d.pen.y == d.top {
				d.scroll(d.top, -1)
			} else {
				d.pen.y = max(d.pen.y-1, 0)
			}
			d.pen.over = false
		case "H":
			d.stops[d.pen.x] = true
		case "c":
			passed := d.passed.String()
			*d = *newDesk()
			d.passed.WriteString(passed)
		case "(0", "(B":
			d.pen.lines[0] = c == "\x1b(0"
		case ")0", ")B":
			d.pen.lines[1] = c == "\x1b)0"
		}
	case c == "\r":
		d.pen.x, d.pen.over = 0, false
	case c == "\n" || c == "\v" || c == "\f":
		d.lower()
	case c == "\b":
		d.pen.x, d.pen.over = max(d.pen.x-1, 0), false
	case c == "\t":
		d.stop(1)
	case c == "\x0e" || c == "\x0f":
		d.pen.shift = int('\x0f' - c[0])
	case c[0] >= ' ' && c[0] != 0x7f:
		d.char(c)
	}
}

// onPaper is what in leaves on the screen, what stands out of it by being the other
// way round between the marks, and what of it goes on.
func onPaper(in string) (d *desk) {
	d = newDesk()
	for _, c := range token.FindAllString(in, -1) {
		was := d.on
		d.take(c)
		if was == 0 && d.on == 0 || was == 1 && d.on == 0 && c == "\x1bc" {
			d.passed.WriteString(c)
		}
	}
	return d
}

func (d *desk) rows() []string {
	var rows []string
	for _, r := range d.pages[d.on] {
		var b strings.Builder
		for _, s := range r {
			b.WriteString(s.c)
		}
		rows = append(rows, strings.TrimRight(strings.ReplaceAll(b.String(), never, " "), " "))
	}
	return rows
}

// turned is what of row y is the other way round, without blanks; "" if some of it is on
// a ground of its own, and may be marked for that.
func (d *desk) turned(y int) string {
	var b strings.Builder
	for _, s := range d.pages[d.on][y] {
		if s.ground != "" {
			return ""
		}
		if s.reverse && s.c != never {
			b.WriteString(s.c)
		}
	}
	return squeeze(b.String())
}
