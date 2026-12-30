package lines

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Plain is what of a stranger's text is shown: one line, of most characters
// at most, and nothing in it that a terminal would obey rather than show.
// ESC ]52 could otherwise write to the clipboard, and U+202E turns what
// follows around.
func Plain(text string, most int) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.Is(unicode.C, r) || r == utf8.RuneError || r == '\u2028' || r == '\u2029':
			return -1
		}
		return r
	}, text)
	return Short(strings.TrimSpace(text), most)
}

// Short is s, or its first n characters.
func Short(s string, n int) string {
	for i := range s {
		if n--; n < 0 {
			return s[:i] + "…"
		}
	}
	return s
}
