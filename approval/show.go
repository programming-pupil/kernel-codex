package approval

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The user agrees to what they see, and what runs is what was written. A
// terminal does not show the two the same: a carriage return has the next
// words written over the last ones, ESC[2K wipes the line, U+202E turns the
// rest of it around, a zero-width space splits a name nobody sees split, and а
// is not a. Show writes those out. It knows what is listed below, and no more:
// some letter of some script will look like another that is not in the list.

// Show is s with everything a terminal would not show, or would show as
// something else, written out between ‹ and ›: ‹esc›, ‹cr›, ‹U+202E›. A line
// break stays one: whoever prints it sets the lines apart from its own. What is
// between two such marks is what is there, and nothing else is: no two strings
// are shown the same, for a ‹ in s is written out too.
//
// Written out are control characters, the ones that turn the direction of the
// text, or have no width, or look like a space and are none, bytes that are no
// UTF-8, the signs that look like / - . or : and are none (github.com∕x@evil.test
// is at evil.test), and letters that look Latin, in a word that has Latin ones
// (сurl, with a Cyrillic с). A word all of one script is let be: отчет.csv may
// well be a file.
func Show(s string) string { return show(s, false) }

// Shown is r.Text as it is to be shown. The tabs at the start of its lines are
// what code is indented with, and so many that nobody would read on if each was a
// mark: they are drawn, ⇥ and three blanks, and a ⇥ in Text is a mark. What is
// typed at a program has no such lines: a tab is a key there.
func (r Request) Shown() string { return show(r.Text, r.Kind != Keys) }

// Hides says whether shown, which Show or Shown made, has marks: whether anything in
// it would not have been seen.
func Hides(shown string) bool { return strings.Contains(shown, "‹") }

func show(s string, indented bool) string {
	var b strings.Builder
	b.Grow(len(s))
	latin := mixed(s)
	start, front := 0, true // of the line; so far there was nothing but blanks in it, and the + or - of a patch
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\n':
			start, front = i+1, true
		case r == '\t' && front && indented:
			b.WriteString("⇥   ")
			i += n
			continue
		case r != ' ' && (i > start || r != '+' && r != '-'):
			front = false
		}
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, "‹0x%02X›", s[i])
		case r == '\n' || !hidden(r) && !latin[i]:
			b.WriteRune(r)
		case names[r] != "":
			b.WriteString("‹" + names[r] + "›")
		default:
			fmt.Fprintf(&b, "‹U+%04X›", r)
		}
		i += n
	}
	return b.String()
}

// narrow look like / / / - - - . : : and ! and are none, and are no wider. Those that
// are (：／) anybody can see, and dashes (–) stand in many a text.
const narrow = "\u2044\u2215\u29f8\u2010\u2011\u2212\u2024\u2236\ua789\u01c3"

var names = map[rune]string{0: "nul", '\a': "bel", '\b': "bs", '\t': "tab", '\v': "vt", '\f': "ff", '\r': "cr", 0x1b: "esc", 0x7f: "del"}

// hidden says whether a terminal shows r as nothing, as a blank, or not at all
// as what it is.
func hidden(r rune) bool {
	switch {
	case r == ' ':
		return false
	case r == '‹', r == '⇥', !unicode.IsGraphic(r), unicode.IsSpace(r):
		return true // IsGraphic: no controls, no format characters (Cf: the directions, the zero widths), none unassigned
	case r == 0x034f, r == 0x115f, r == 0x1160, r == 0x17b4, r == 0x17b5, r == 0x2800, r == 0x3164, r == 0xffa0:
		return true // graphic, says Unicode, and drawn as nothing
	case r >= 0xfe00 && r <= 0xfe0f, r >= 0xe0100 && r <= 0xe01ef:
		return true // variation selectors
	case strings.ContainsRune(narrow, r):
		return true
	}
	return false
}

// mixed is where in s a letter stands that looks Latin and is not, in a word
// with Latin ones.
func mixed(s string) map[int]bool {
	var out map[int]bool
	var odd []int
	ascii := false
	end := func() {
		if ascii {
			for _, i := range odd {
				if out == nil {
					out = map[int]bool{}
				}
				out[i] = true
			}
		}
		odd, ascii = odd[:0], false
	}
	for i, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r):
			end()
		case r < utf8.RuneSelf:
			ascii = ascii || r > '9'
		case unicode.In(r, unicode.Cyrillic, unicode.Greek, unicode.Armenian, unicode.Cherokee) || r >= 0xff10 && r <= 0xff5a || r >= 0x1d400 && r <= 0x1d7ff:
			odd = append(odd, i)
		}
	}
	end()
	return out
}

// Shorten is shown, what Show made, with its middle left out if it has more than
// lines lines or chars characters: the start and the end stay, and between them
// a line says how much is missing. A command hides best where nobody looks, so
// both ends are there, and what is not is counted. left is how many characters
// that is; 0: all of it is there.
func Shorten(shown string, lines, chars int) (short string, left int) {
	total := utf8.RuneCountInString(shown)
	if total <= chars && strings.Count(shown, "\n") < lines {
		return shown, 0
	}
	head, tail := ends(shown, max(lines/2, 1), max(chars/2, 1))
	if head >= tail {
		return shown, 0
	}
	left = utf8.RuneCountInString(shown[head:tail])
	return strings.TrimSuffix(shown[:head], "\n") + fmt.Sprintf("\n… %d characters not shown …\n", left) + strings.TrimPrefix(shown[tail:], "\n"), left
}

// ends is where the first part of s ends, and where the last one starts, of
// lines lines and chars characters each at most. Neither cuts a mark in two.
func ends(s string, lines, chars int) (head, tail int) {
	head, tail = len(s), 0
	n, ls := 0, 0
	for i, r := range s {
		if n == chars || ls == lines {
			head = i
			break
		}
		n++
		if r == '\n' {
			ls++
		}
	}
	n, ls = 0, 0
	for i := len(s); i > 0; {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		if r == '\n' {
			ls++
		}
		if n == chars || ls == lines {
			tail = i
			break
		}
		n++
		i -= size
	}
	if open := strings.LastIndex(s[:head], "‹"); open >= 0 && !strings.Contains(s[open:head], "›") {
		head = open
	}
	if shut := strings.Index(s[tail:], "›"); shut >= 0 && !strings.Contains(s[tail:tail+shut], "‹") {
		tail += shut + len("›")
	}
	return head, tail
}
