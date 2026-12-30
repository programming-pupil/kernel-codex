// Package excerpt cuts a text that is too long for the model to read, and
// says that it did.
//
// What a tool returns is read once and paid for with every request that
// follows, and it may be anything: a build log of three megabytes is more
// than a million tokens, which no model takes. So a part of it is left out,
// the middle: the start says what was going on, the end how it went. Up to
// Lesson 90 each tool that put out much had a way of its own to do it; this is
// the one way, for all of them.
//
// Codex: utils/string/src/truncate.rs, utils/output-truncation.
package excerpt

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Limit is how much of a text stays: so many tokens, or so many bytes. Codex:
// TruncationPolicy.
type Limit = models.TruncationPolicy

// Default is how many tokens stay when nobody said: neither the model, in the
// call, nor its catalog entry. Codex: DEFAULT_MAX_OUTPUT_TOKENS, and what every
// entry of its catalog says.
const Default = 10_000

// InTokens is a Limit of n tokens.
func InTokens(n int64) Limit { return Limit{Mode: models.Tokens, Limit: n} }

// Two rulers say how long a text is, and the longer one counts.
//
// One is Codex's: 4 bytes are a token. The other goes by what the characters
// are (tokencount.Text, Lesson 88). In prose, code and Chinese the two agree.
// In what tools put out most, logs, tables and JSON, a token is 2 bytes or so:
// by the first ruler alone, the 10,000 tokens a model's catalog entry lets
// stay of a log are more than 16,000, and the number the model reads in the
// warning is as wrong. The first one is there still for what the second is
// blind to, 100,000 spaces in a row are one token to it; and so that no more
// stays than Codex would leave.
//
// Everything here is in quarters of a token: a byte is one to the first ruler,
// and to the second they are what it adds up.

// quarters is how long s is.
func quarters(s string) int64 { return max(int64(len(s)), tokencount.Quarters(s)) }

// Tokens is about how many tokens s takes.
func Tokens(s string) int { return int((quarters(s) + 3) / 4) }

// Fits says whether all of s may stay.
func Fits(s string, l Limit) bool {
	if l.Mode == models.Tokens {
		return quarters(s) <= 4*l.Limit
	}
	return int64(len(s)) <= l.Limit
}

// Least is the smaller of the two: n tokens, what a call asks for, and l, what
// the model's catalog entry lets stay of a tool's output. A model asks for
// more than that in vain ("larger requests may be capped by policy", the
// tools' descriptions say). An l not set caps nothing. Of a token and a limit
// in bytes, a token is 4. Codex: model_output_policy
// (core/src/tools/context.rs).
func Least(n int, l Limit) Limit {
	most := 4 * l.Limit
	if l.Mode != models.Tokens {
		most = l.Limit
	}
	if asked := InTokens(int64(n)); l.Limit <= 0 || 4*asked.Limit < most {
		return asked
	}
	return l
}

// Middle is s cut to l, if it is longer: its start and its end, half of l
// each, and between them how much is gone, in tokens, or in characters for an l
// in bytes. It cuts between characters only: no half of one is left.
//
// The words are Codex's (truncate_text), the number is not: Codex says how
// much s was over l, which is less than what is gone if a character was in the
// way of the cut. Here it is the length of the piece that was taken out, by
// the ruler everything else is measured with.
func Middle(s string, l Limit) string {
	if Fits(s, l) {
		return s
	}
	half := l.Limit / 2
	if l.Mode != models.Tokens {
		start, end := floorRune(s, int(half)), ceilRune(s, len(s)-int(l.Limit-half))
		return s[:start] + fmt.Sprintf("…%d chars truncated…", utf8.RuneCountInString(s[start:end])) + s[end:]
	}
	room := 4 * l.Limit
	start, end := head(s, room/2), tail(s, room-room/2)
	return s[:start] + fmt.Sprintf("…%d tokens truncated…", Tokens(s[start:end])) + s[end:]
}

// head is where the longest start of s ends that is no longer than room
// quarters.
func head(s string, room int64) int {
	most := floorRune(s, int(min(room, int64(len(s))))) // by the first ruler
	over := sort.Search(most+1, func(i int) bool { return tokencount.Quarters(s[:floorRune(s, i)]) > room })
	return floorRune(s, over-1)
}

// tail is where the longest end of s starts that is no longer than room
// quarters.
func tail(s string, room int64) int {
	from := len(s) - int(min(room, int64(len(s))))
	return ceilRune(s, from+sort.Search(len(s)-from, func(i int) bool { return tokencount.Quarters(s[ceilRune(s, from+i):]) <= room }))
}

// Warned is Middle, and of a text that was cut it says so before it begins:
// how many tokens it was, and how many lines. The model then knows it did not
// see everything, and can ask for less (a grep, a tail). Codex's words
// (formatted_truncate_text).
func Warned(s string, l Limit) string {
	if Fits(s, l) {
		return s
	}
	return Warning(Tokens(s)) + fmt.Sprintf("Total output lines: %d\n\n", Lines(s)) + Middle(s, l)
}

// Warning is the line a text that was cut starts with; it was of so many
// tokens.
func Warning(tokens int) string {
	return fmt.Sprintf("Warning: truncated output (original token count: %d)\n", tokens)
}

// floorRune is the start of the rune at byte i of s, i itself if a rune
// starts there.
func floorRune(s string, i int) int {
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

// ceilRune is the start of the first rune at byte i of s or after it.
func ceilRune(s string, i int) int {
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

// Lines counts the lines of s as Rust's str::lines does: a last line needs no
// newline, and a newline at the end starts no line.
func Lines(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}
