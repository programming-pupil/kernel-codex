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
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/models"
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

// Tokens are not counted, but guessed from bytes, 4 to a token, as Codex
// guesses them: counting them would need the model's tokenizer, and what is
// cut needs no more than a guess.

const bytesPerToken = 4

// TokensOf guesses how many tokens n bytes are, rounding up.
func TokensOf(n int) int { return (n + bytesPerToken - 1) / bytesPerToken }

// Tokens is about how many tokens s takes.
func Tokens(s string) int { return TokensOf(len(s)) }

// bytes is how many bytes of a text l lets stay.
func bytes(l Limit) int {
	if l.Mode == models.Tokens {
		return int(l.Limit) * bytesPerToken
	}
	return int(l.Limit)
}

// Fits says whether all of s may stay.
func Fits(s string, l Limit) bool { return len(s) <= bytes(l) }

// Least is the smaller of the two: n tokens, what a call asks for, and l, what
// the model's catalog entry lets stay of a tool's output. A model asks for
// more than that in vain ("larger requests may be capped by policy", the
// tools' descriptions say). An l not set caps nothing. Codex:
// model_output_policy (core/src/tools/context.rs).
func Least(n int, l Limit) Limit {
	asked := InTokens(int64(n))
	if l.Limit <= 0 || bytes(asked) < bytes(l) {
		return asked
	}
	return l
}

// Middle is s cut to l, if it is longer: its start and its end, half of l
// each, and between them how much is gone, in tokens, or in characters for an l
// in bytes. It cuts between characters only. Codex: truncate_text, with
// plan_token_truncation and truncate_middle_chars.
func Middle(s string, l Limit) string {
	limit := bytes(l)
	if len(s) <= limit {
		return s
	}
	left := limit / 2
	right := limit - left
	if l.Mode == models.Tokens {
		start := floorRune(s, left)
		end := ceilRune(s, len(s)-right)
		removed := TokensOf(len(s) - limit) // what is over the budget, not what was cut
		return s[:start] + fmt.Sprintf("…%d tokens truncated…", removed) + s[end:]
	}
	// Codex's split_string: the runes that end within left, the runes that
	// start at len-right or after, and the count of those in between.
	prefixEnd, suffixStart, removed := 0, len(s), 0
	suffixStarted := false
	for i, r := range s {
		end := i + utf8.RuneLen(r)
		switch {
		case end <= left:
			prefixEnd = end
		case i >= len(s)-right:
			if !suffixStarted {
				suffixStart, suffixStarted = i, true
			}
		default:
			removed++
		}
	}
	suffixStart = max(suffixStart, prefixEnd)
	return s[:prefixEnd] + fmt.Sprintf("…%d chars truncated…", removed) + s[suffixStart:]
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
