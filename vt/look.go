package vt

import "strings"

// Picture is how the screen looks at a time.
type Picture struct {
	// Lines are its rows, without the blanks at their ends, nor the blank rows at
	// the end. What stands out in one is between Open and Close.
	Lines  []string
	Marked bool // whether anything stands out
	// Last is what stands out and was written after all else that does, if there is
	// any telling: of a list with the chosen item in it, and a question on top with its
	// button, that is the button, and the one that a key goes to.
	Last string

	// Where the cursor is, if it is shown: in Row, counted from 1, else 0; and what
	// of that row is before it, "" if that is blank, and what after. No marks.
	Row           int
	Before, After string
}

// Open and Close are around what stands out on the screen: what is written the other
// way round, light on dark for dark on light, or on a ground of another color than
// what is above it and below. In a menu, that is mostly all there is to say which of
// the items is the one chosen.
const (
	Open  = "⟦"
	Close = "⟧"
)

// Look is how the screen looks now.
func (t *Terminal) Look() Picture {
	var p Picture
	g := t.grounds()
	var last uint64
	n := 0 // how many stand out
	for y, row := range t.on.rows {
		p.Lines = append(p.Lines, markedLine(row, func(x int) bool { return row[x].look.reverse || g.standOut(y, x) }, func(piece []cell) {
			// A program that draws the whole screen anew goes from the top down, and
			// what is further down is no news. Only where it went up again in between
			// was the one drawn after the other.
			var at uint64
			for _, c := range piece {
				at = max(at, c.sweep)
			}
			switch n++; {
			case n == 1 || at > last:
				p.Last, last = text(piece), at
			case at == last:
				p.Last = ""
			}
		}))
	}
	if p.Marked = n > 0; n == 1 {
		p.Last = ""
	}
	for n := len(p.Lines); n > 0 && p.Lines[n-1] == ""; n-- {
		p.Lines = p.Lines[:n-1]
	}
	if !t.hidden {
		row, x := t.on.rows[t.at.y], t.at.x
		if t.at.full {
			x = t.cols
		}
		p.Row, p.After = t.at.y+1, line(row[x:])
		if p.Before = text(row[:x]); strings.TrimSpace(p.Before) == "" {
			p.Before = ""
		}
	}
	return p
}

// markedLine is line, with marks around the pieces of it that stand out, but for the
// blanks at their ends. A mark takes the place of a blank, if there is one, and what
// is after it stays in its column. each gets the pieces.
func markedLine(row []cell, out func(x int) bool, each func([]cell)) string {
	written := func(x int) bool { return row[x].w < 0 || row[x].r != 0 && row[x].r != ' ' }
	var b strings.Builder
	from := 0 // what is before is in b
	for x := 0; x < len(row); {
		start := x
		for x < len(row) && out(x) {
			x++
		}
		end := x
		for start < end && !written(start) {
			start++
		}
		for start < end && !written(end-1) {
			end--
		}
		if start == end {
			x = max(x, start+1)
			continue
		}
		before := start
		if start > from && !written(start-1) {
			before--
		}
		b.WriteString(text(row[from:before]) + Open + text(row[start:end]) + Close)
		each(row[start:end])
		if from = end; end < len(row) && !written(end) {
			from++
		}
		x = max(x, from)
	}
	b.WriteString(line(row[from:]))
	return strings.TrimRight(b.String(), " ")
}

// grounds is what the colors of the ground say on a page.
type grounds struct {
	page [][]cell
	rows map[uint32]int // on how many rows each of them is
}

func (t *Terminal) grounds() grounds {
	g := grounds{t.on.rows, map[uint32]int{}}
	for _, row := range g.page {
		here := map[uint32]bool{}
		for _, c := range row {
			if c := c.look.ground; c != 0 && !here[c] {
				here[c] = true
				g.rows[c]++
			}
		}
	}
	for c, n := range g.rows {
		if n > t.rows/4 { // a table with every other row on a darker one, a window
			delete(g.rows, c)
		}
	}
	return g
}

// standOut says whether the ground there is another than above it and below, and a rarer
// one: of a menu's items on gray the blue one stands out, and not the gray one next to
// it.
func (g grounds) standOut(y, x int) bool {
	c := g.page[y][x].look.ground
	n := g.rows[c]
	if n == 0 {
		return false
	}
	for _, other := range []int{y - 1, y + 1} {
		if other < 0 || other >= len(g.page) {
			continue
		}
		o := g.page[other][x].look.ground
		if o == c || g.rows[o] > 0 && g.rows[o] <= n {
			return false
		}
	}
	return true
}

// line is what is in row, without the blanks at its end.
func line(row []cell) string { return strings.TrimRight(text(row), " ") }

// text is what is in row. Where nothing was written, there is a blank.
func text(row []cell) string {
	var b strings.Builder
	for _, c := range row {
		switch {
		case c.w < 0:
		case c.r == 0:
			b.WriteByte(' ')
		default:
			b.WriteRune(c.r)
			b.WriteString(c.more)
		}
	}
	return b.String()
}
