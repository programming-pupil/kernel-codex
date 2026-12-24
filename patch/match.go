package patch

import (
	"strings"
	"unicode"
)

// level is how closely a line of the patch must match the file's. A model
// copies code from memory: it drops the spaces at the end of a line,
// writes ' where the file has ’, or starts a method at the left margin.
// find tries the levels one after the other, the closest first. They are
// Codex's (seek_sequence.rs).
type level int

const (
	exact    level = iota
	trailing       // the spaces at the end of a line do not matter
	around         // nor those at its start: the indentation
	folded         // nor whether quotes, dashes and spaces are typographic
	levels
)

// key is what two lines must have in common to match at l.
func (l level) key(s string) string {
	switch l {
	case exact:
		return s
	case trailing:
		return strings.TrimRightFunc(s, unicode.IsSpace)
	case around:
		return strings.TrimSpace(s)
	default:
		return strings.Map(fold, strings.TrimSpace(s))
	}
}

// fold is r in ASCII, if it is one of the typographic characters editors
// and word processors put for one: Codex's list (normalise).
func fold(r rune) rune {
	switch {
	case r >= '\u2010' && r <= '\u2015', r == '\u2212': // ‐ ‑ ‒ – — ― −
		return '-'
	case r >= '\u2018' && r <= '\u201b': // ‘ ’ ‚ ‛
		return '\''
	case r >= '\u201c' && r <= '\u201f': // “ ” „ ‟
		return '"'
	case r == '\u00a0', r >= '\u2002' && r <= '\u200a', r == '\u202f', r == '\u205f', r == '\u3000':
		return ' '
	}
	return r
}

// index is a file's lines, by the key each has at a level: worked out when
// a level is first tried, and once, however many chunks look there.
type index struct {
	lines []string
	keys  [levels][]string
}

func (x *index) at(l level) []string {
	if x.keys[l] == nil {
		x.keys[l] = make([]string, len(x.lines))
		for i, s := range x.lines {
			x.keys[l][i] = l.key(s)
		}
	}
	return x.keys[l]
}

// find looks for the lines want, one below the other, from line from on,
// or, with atEnd, only as the last lines of the file. It returns every
// place they are at, at the closest level that has any.
//
// The level goes before the place: a line that matches exactly further
// down wins over one that nearly matches higher up. Codex takes the first
// place and says nothing of the others.
func (x *index) find(want []string, from int, atEnd bool) (places []int, l level) {
	last := len(x.lines) - len(want)
	if atEnd {
		from = max(from, last)
	}
	for l = exact; l < levels; l++ {
		keys := make([]string, len(want))
		for i, s := range want {
			keys[i] = l.key(s)
		}
		have := x.at(l)
	next:
		for i := from; i <= last; i++ {
			for j, k := range keys {
				if have[i+j] != k {
					continue next
				}
			}
			places = append(places, i)
		}
		if places != nil {
			return places, l
		}
	}
	return nil, 0
}
