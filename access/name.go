package access

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// SameName says whether a disk may take a and b for one name. macOS's does for .GIT and .git, for
// é in one letter and é in two (an e, and a mark to put on it), and even for ß and SS.
//
// Of what is there, nobody has to guess: the disk says which file it is. This is for a name that is
// not there yet, and for a pattern. It errs on the side of yes, on every system, so it is only asked
// where yes means "better not".
func SameName(a, b string) bool {
	if ascii(a) && ascii(b) { // most are, and with a thousand lines each is compared with each (Lesson 120)
		return strings.EqualFold(a, b)
	}
	return a == b || slices.EqualFunc(letters(a), letters(b), sameLetter)
}

// letter is a letter, and the marks that come after it and belong to it.
type letter []rune

// letters takes name apart, with the difference between small and big letters gone.
func letters(name string) []letter {
	var all []letter
	for _, r := range name {
		if unicode.Is(unicode.Cf, r) { // not to be seen: a disk of old macOS's passes over it
			continue
		}
		for _, r := range cmp.Or(wide[r], string(r)) {
			r = small(r)
			if isMark(r) && len(all) > 0 {
				all[len(all)-1] = append(all[len(all)-1], r)
			} else {
				all = append(all, letter{r})
			}
		}
	}
	return all
}

// wide are the letters that are two or three once their size does not matter.
var wide = map[rune]string{
	'ß': "ss", 'ẞ': "ss", 'ﬀ': "ff", 'ﬁ': "fi", 'ﬂ': "fl", 'ﬃ': "ffi", 'ﬄ': "ffl", 'ﬅ': "st", 'ﬆ': "st", 'İ': "i\u0307",
}

// small is one of the letters that are r in another size: of k, K and the sign for Kelvin, always the
// same one.
func small(r rune) rune {
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return least
}

// isMark says whether r goes on the letter before it. The parts of a Korean syllable do as well.
func isMark(r rune) bool {
	return unicode.Is(unicode.Mn, r) || r >= 0x1161 && r <= 0x11ff
}

// sameLetter says whether a and b may be one letter: they are written the same, or one has its marks
// in it and the other behind it. Which letter é is without its mark takes a table to know; that it
// is not in ASCII is enough here.
func sameLetter(a, b letter) bool {
	if slices.Equal(a, b) {
		return true
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) < len(b) && a[0] > unicode.MaxASCII
}

// Glob is a pattern: what a path may look like, one piece for each folder.
type Glob struct {
	text  string
	parts [][]string // for each way to read a {a,b} in it
}

func (g *Glob) String() string { return g.text }

// Match says whether g fits the way down that steps are, or the beginning of it: what is in a folder
// that it fits is as little to be read.
func (g *Glob) Match(steps []Step) bool {
	return slices.ContainsFunc(g.parts, func(parts []string) bool { return fits(parts, steps) })
}

// fits goes back to the last ** only, and never to one before it: what stands between two of them may as well
// be where it is found first. To try each with each takes hours for a pattern of twelve.
func fits(parts []string, steps []Step) bool {
	back, from := -1, 0 // the part behind the last **, and the first step it has not been tried at
	for i, k := 0, 0; ; {
		switch {
		case i == len(parts):
			return true
		case parts[i] == "**":
			i++
			back, from = i, k
			continue
		case k < len(steps) && steps[k].looksLike(parts[i]):
			i, k = i+1, k+1
			continue
		case back < 0 || from >= len(steps):
			return false
		}
		from++
		i, k = back, from
	}
}

func (s Step) looksLike(part string) bool {
	return slices.ContainsFunc(append([]string{s.Name}, s.Also...), func(name string) bool {
		return matchName(part, name) || SameName(part, name) // a file may be called [id].tsx
	})
}

// matchName says whether name looks like pattern: * is any letters, ? is one, [a-c] one of those.
func matchName(pattern, name string) bool {
	return matchLetters([]rune(pattern), letters(name))
}

// matchLetters goes back to the last * only, as fits does.
func matchLetters(p []rune, name []letter) bool {
	var behind []rune // the last *
	var from []letter // what it has not been tried to end before
	star := false
	for len(p) > 0 || len(name) > 0 {
		if len(p) > 0 && p[0] == '*' {
			star, behind, from = true, p[1:], name
			p = p[1:]
			continue
		}
		if len(p) > 0 {
			if rest, left, ok := matchOne(p, name); ok {
				p, name = rest, left
				continue
			}
		}
		if !star || len(from) == 0 {
			return false
		}
		from = from[1:]
		p, name = behind, from
	}
	return true
}

// matchOne takes the first piece of p, which is no *, and what it fits, from both.
func matchOne(p []rune, name []letter) (rest []rune, left []letter, ok bool) {
	if len(name) == 0 {
		return nil, nil, false
	}
	switch p[0] {
	case '?':
		return p[1:], name[1:], true
	case '[':
		in, rest, _ := class(p)
		return rest, name[1:], in(name[0])
	case '\\':
		if len(p) > 1 {
			p = p[1:]
		}
	}
	// As many of the pattern's letters as are one: a letter, its marks, and what ß is.
	n := 1
	for n < len(p) && isMark(p[n]) {
		n++
	}
	for _, l := range letters(string(p[:n])) {
		if len(name) == 0 || !sameLetter(l, name[0]) {
			return nil, nil, false
		}
		name = name[1:]
	}
	return p[n:], name, true
}

// readClass reads the [a-c] that p begins with: what is in it, or not in it, and what comes after it. ok is false if it
// has no end.
func readClass(p []rune) (spans [][2]rune, not bool, rest []rune, ok bool) {
	i := 1
	not = i < len(p) && (p[i] == '!' || p[i] == '^')
	if not {
		i++
	}
	start := i
	for ; i < len(p) && (p[i] != ']' || i == start); i++ {
		from := p[i]
		if from == '\\' && i+1 < len(p) {
			i++
			from = p[i]
		}
		to := from
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			i += 2
			to = p[i]
		}
		spans = append(spans, [2]rune{from, to})
	}
	if i >= len(p) {
		return nil, false, nil, false
	}
	return spans, not, p[i+1:], true
}

// class is readClass, asked of a letter.
func class(p []rune) (in func(letter) bool, rest []rune, ok bool) {
	spans, not, rest, ok := readClass(p)
	if !ok {
		return nil, nil, false
	}
	return func(l letter) bool {
		if len(l) > 1 { // with a mark: it may be one letter on the disk, and which one takes a table to know
			return true
		}
		has := slices.ContainsFunc(spans, func(s [2]rune) bool {
			for r := l[0]; ; {
				if s[0] <= r && r <= s[1] {
					return true
				}
				if r = unicode.SimpleFold(r); r == l[0] {
					return false
				}
			}
		})
		return has != not
	}, rest, true
}

// NewGlob reads a pattern: names with / between them, as of a path, and in them * for any letters, ?
// for one, [a-c] for one of those, {a,b} for a or b, \ before one of these that is only itself. **, in
// the place of a name, is any number of folders, or none.
//
// One that is not finished is an error, and never a pattern that fits nothing: whoever wrote it
// counts on it.
func NewGlob(text string) (*Glob, error) {
	g := &Glob{text: text}
	all, err := braces(text)
	if err != nil {
		return nil, err
	}
	for _, one := range all {
		parts := strings.Split(one, "/")
		for _, part := range parts {
			if part == "" || part == "." || part == ".." {
				return nil, fmt.Errorf("%q in a pattern is no name", part)
			}
			for p := []rune(part); len(p) > 0; {
				switch {
				case p[0] == '\\' && len(p) == 1:
					return nil, errors.New("there is nothing behind the \\ at the end")
				case p[0] == '\\':
					p = p[2:]
				case p[0] == '[':
					_, rest, ok := class(p)
					if !ok {
						return nil, errors.New("a [ without its ]: for a name that has one in it, write \\[")
					}
					p = rest
				default:
					p = p[1:]
				}
			}
		}
		g.parts = append(g.parts, parts)
	}
	return g, nil
}

// mostBraces is how many patterns one may stand for: sixteen {a,b} in a row are 65,536.
const mostBraces = 1000

// braces are the patterns that one with {a,b} in it stands for.
func braces(text string) ([]string, error) {
	open, depth := -1, 0
	var commas []int
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '{':
			if depth++; depth > 1 {
				return nil, errors.New("a { inside a {")
			}
			open = i
		case ',':
			if depth == 1 {
				commas = append(commas, i)
			}
		case '}':
			if depth == 0 {
				continue
			}
			rest, err := braces(text[i+1:])
			if err != nil {
				return nil, err
			}
			var all []string
			from := open + 1
			for _, to := range append(commas, i) {
				for _, r := range rest {
					all = append(all, text[:open]+text[from:to]+r)
				}
				if len(all) > mostBraces {
					return nil, fmt.Errorf("its {a,b} stand for more than %d patterns: write some of them on a line of their own", mostBraces)
				}
				from = to + 1
			}
			return all, nil
		}
	}
	if depth > 0 {
		return nil, errors.New("a { without its }: for a name that has one in it, write \\{")
	}
	return []string{text}, nil
}

// isGlob says whether text is a pattern, and no path.
func isGlob(text string) bool { return strings.ContainsAny(text, `*?[{\`) }
