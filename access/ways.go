package access

import "strings"

// Lesson 120: a pattern for whoever cannot call Match. A cage is a list of rules that the system goes through, and it
// has a language of its own for what a name may look like.

// Name is one of the names that a pattern is made of.
type Name struct {
	Deep bool   // **: any number of folders, or none
	Text string // as it is written: a file may be called so, to the letter ([id].tsx)
	// Pieces are what the name is made of, one after the other.
	Pieces []Piece
}

// Piece is a part of a name: letters as they are; or * (Any); or one letter, which is in Spans, or not in them (Not).
// With neither Spans nor Text, and not Any, it is ?.
type Piece struct {
	Text  string
	Any   bool
	Not   bool
	Spans [][2]rune
}

// One says whether p stands for one letter that is not said.
func (p Piece) One() bool { return p.Text == "" && !p.Any }

// Ways are the patterns that g stands for, of which one has to fit: {a,b} makes two of it. Each is the names from
// where it begins on.
func (g *Glob) Ways() [][]Name {
	all := make([][]Name, 0, len(g.parts))
	for _, parts := range g.parts {
		var way []Name
		for _, part := range parts {
			if part == "**" {
				way = append(way, Name{Deep: true})
				continue
			}
			way = append(way, Name{Text: part, Pieces: pieces([]rune(part))})
		}
		all = append(all, way)
	}
	return all
}

func pieces(p []rune) (all []Piece) {
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			all = append(all, Piece{Text: text.String()})
			text.Reset()
		}
	}
	for len(p) > 0 {
		switch p[0] {
		case '*':
			flush()
			all = append(all, Piece{Any: true})
		case '?':
			flush()
			all = append(all, Piece{})
		case '[':
			flush()
			spans, not, rest, _ := readClass(p) // NewGlob has seen to it
			all = append(all, Piece{Not: not, Spans: spans})
			p = rest
			continue
		case '\\':
			if len(p) > 1 {
				p = p[1:]
			}
			text.WriteRune(p[0])
		default:
			text.WriteRune(p[0])
		}
		p = p[1:]
	}
	flush()
	return all
}

// MayEnd says whether what is called name may be where a way ends that g fits. It is quick, and says yes if that takes
// more than a look: who goes through a big project asks this first, and then Match.
func (g *Glob) MayEnd(name string) bool {
	if !ascii(name) {
		return true
	}
	for _, parts := range g.parts {
		last := parts[len(parts)-1]
		tail := last[strings.LastIndexAny(last, `*?]\`)+1:]
		if last == "**" || !ascii(tail) || len(name) >= len(tail) && strings.EqualFold(name[len(name)-len(tail):], tail) || strings.EqualFold(name, last) {
			return true
		}
	}
	return false
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
