package wash_test

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A terminal, the way one would explain it on squared paper: slow, everything at
// once, all lines kept, one string to a square. The washer has to come to the
// same, whatever is written to it, in whatever pieces.
//
// It knows nothing of lines that come again: wide lines and runs are for other
// tests.

// token is one thing a terminal reads: a code, or a character.
var token = regexp.MustCompile(`(?s)` +
	"\x1b\\[[\x20-\x3f]{0,62}[\x40-\x7e]|" + // a code with letters
	"\x1b[\\]P_^X][^\x07\x1b\n]*(?:\x07|\x1b\\\\)|" + // a title, a link
	"\x1b(?:[\x20-\x2f]{1,62}[\x30-\x7e]|[\x30-\x4fQ-WYZ\\\\`-\x7e])|" + // a short one
	"\r*\r\n|.")

type square = string // "": the second half of what is in the square before

type sheet struct {
	rows [][]square
	ends []string
	top  int // no line above can be reached any more
	y, x int
}

func (s *sheet) row() []square { return s.rows[s.y] }

func (s *sheet) next(end string) {
	if s.ends[s.y] == "" {
		s.ends[s.y] = end
	}
	s.y++
	s.x = 0
	for s.y >= len(s.rows) {
		s.rows, s.ends = append(s.rows, nil), append(s.ends, "")
	}
	s.top = max(s.top, len(s.rows)-24)
}

func (s *sheet) leave() {
	last := len(s.rows) - 1
	s.y = last
	if len(s.rows[last]) > 0 {
		s.next("\n")
	}
	s.top, s.x = s.y, 0
}

// hole makes blanks of the character that x is in the middle of.
func (s *sheet) hole(x int) {
	r := s.row()
	if x >= len(r) || r[x] != "" {
		return
	}
	for r[x] == "" {
		x--
	}
	for r[x] = " "; x+1 < len(r) && r[x+1] == ""; x++ {
		r[x+1] = " "
	}
}

func (s *sheet) char(c string) {
	ch, _ := utf8.DecodeRuneInString(c)
	n := columns(ch)
	if c == "\t" {
		n = 8 - s.x%8
		if s.x < len(s.row()) {
			s.x += n
			return
		}
	}
	if n == 0 {
		if at := s.x - 1; at >= 0 && at < len(s.row()) {
			for s.row()[at] == "" {
				at--
			}
			if _, first := utf8.DecodeRuneInString(s.row()[at]); len(s.row()[at])-first < 32 {
				s.row()[at] += c
				return
			}
		}
		n = 1
	}
	for len(s.row()) < s.x+n {
		s.rows[s.y] = append(s.rows[s.y], " ")
	}
	s.hole(s.x)
	s.hole(s.x + n)
	s.row()[s.x] = c
	for i := 1; i < n; i++ {
		s.row()[s.x+i] = ""
	}
	s.x += n
}

func columns(r rune) int {
	switch {
	case r == utf8.RuneError:
		return 1
	case r < ' ' || r == 0x7f || unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r >= 0x2e80 && r < 0xa4d0 && r != 0x303f || r >= 0xac00 && r < 0xd7a4 || r >= 0x1f300 && r < 0x1fb00 || r >= 0xff01 && r <= 0xff60:
		return 2
	}
	return 1
}

func (s *sheet) wipe(from, to int) {
	to = min(to, len(s.row()))
	if from >= to {
		return
	}
	s.hole(from)
	s.hole(to)
	for i := from; i < to; i++ {
		s.row()[i] = " "
	}
	if to == len(s.row()) {
		s.rows[s.y] = s.row()[:from]
	}
}

func (s *sheet) down(n int) {
	s.y = min(max(s.y+n, s.top), s.top+23)
	for s.y >= len(s.rows) {
		if s.ends[len(s.ends)-1] == "" {
			s.ends[len(s.ends)-1] = "\n"
		}
		s.rows, s.ends = append(s.rows, nil), append(s.ends, "")
	}
}

func (s *sheet) code(c string) {
	params, final := c[2:len(c)-1], c[len(c)-1]
	if strings.ContainsAny(params, " !\"#$%&'()*+,-./") {
		return
	}
	if strings.HasPrefix(params, "?") {
		if (final == 'h' || final == 'l') && regexp.MustCompile(`^\?(.*;)?(47|1047|1049)(;.*)?$`).MatchString(params) {
			s.leave()
		}
		return
	}
	if params != "" && params[0] >= '<' {
		return
	}
	first, _, _ := strings.Cut(params, ";")
	first, _, _ = strings.Cut(first, ":")
	n, _ := strconv.Atoi(first)
	times := max(n, 1)
	switch final {
	case 'A':
		s.down(-times)
	case 'B':
		s.down(times)
	case 'C':
		s.x += times
	case 'D':
		s.x = max(s.x-times, 0)
	case 'E':
		s.down(times)
		s.x = 0
	case 'F':
		s.down(-times)
		s.x = 0
	case 'G', '`':
		s.x = times - 1
	case 'K':
		switch n {
		case 1:
			s.wipe(0, s.x+1)
		case 2:
			s.wipe(0, 1<<30)
		default:
			s.wipe(s.x, 1<<30)
		}
	case 'J':
		if n != 0 {
			s.leave()
			return
		}
		s.wipe(s.x, 1<<30)
		s.rows, s.ends = s.rows[:s.y+1], s.ends[:s.y+1]
		s.ends[s.y] = ""
	case 'H', 'f', 'd', 'e', 'a', 'I', 'Z', 'L', 'M', 'S', 'T', 'r', 'P', '@', 'X', 'b', 'u':
		s.leave()
	}
}

// onPaper is what in shows in the end.
func onPaper(in string) string {
	s := &sheet{rows: [][]square{nil}, ends: []string{""}}
	for in != "" {
		c := token.FindString(in)
		if c == "" { // no UTF-8, or an ESC that begins nothing
			c = in[:1]
		}
		in = in[len(c):]
		switch {
		case strings.HasPrefix(c, "\x1b[") && len(c) > 2:
			s.code(c)
		case c == "\x1b", c == "\a", strings.HasPrefix(c, "\x1b]"), strings.HasPrefix(c, "\x1bP"), strings.HasPrefix(c, "\x1b_"), strings.HasPrefix(c, "\x1b^"), strings.HasPrefix(c, "\x1bX"):
		case c[0] == '\x1b':
			if len(c) == 2 && strings.Contains("8DEMc", c[1:]) {
				s.leave()
			}
		case strings.HasSuffix(c, "\r\n"):
			s.next("\r\n")
		case c == "\n":
			s.next("\n")
		case c == "\r":
			s.x = 0
		case c == "\b":
			s.x = max(s.x-1, 0)
		default:
			s.char(c)
		}
	}
	var b strings.Builder
	for i, r := range s.rows {
		b.WriteString(strings.Join(r, "") + s.ends[i])
	}
	return b.String()
}
