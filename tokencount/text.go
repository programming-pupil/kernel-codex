// Package tokencount is about how many tokens a thing takes in a request.
//
// Only the server knows: it cuts the text into tokens, writes the tools its
// own way, puts words of its own around it all, and says how many there were
// once the reply is over. A client wants to know before it sends: whether the
// request fits, whether it is time to make room. OpenAI's API counts a request
// for free (/v1/responses/input_tokens), but that is a second round trip with
// the whole of it, and other servers have no such thing. OpenAI's
// tiktoken cuts text on one's own machine, but the models it knows go up to
// GPT-5 (December 2026).
//
// So kcodex guesses, as Codex does, and guesses as little as it can: what the
// server has counted once, it does not guess again.
package tokencount

import (
	"unicode"
	"unicode/utf8"
)

// Text is about how many tokens s takes. Lesson 88.
//
// It goes by what the characters are, not by how many bytes they take. A
// token is a piece of text that came up often as the vocabulary was made: a
// word is one, " the" with the space before it too, but of the digits of a
// number no more than three go in one, and what never comes up twice, a hash,
// falls to pieces. So:
//
//   - a word of up to 8 letters is one token, and each 4 letters after them
//     one more; a capital starts a word (TestReport is two);
//   - every 3 digits one, and every 3 marks (":[{" is one);
//   - one space is nothing, it belongs to the word after it; more of them, or
//     a new line, are one;
//   - 4 characters of a script written without spaces (Chinese, Japanese,
//     Korean), and 4 symbols (→, ─), are three; an emoji is two;
//   - every 4 letters of any other alphabet, one.
//
// Codex counts a token for every 4 bytes (approx_token_count in
// utils/string/src/truncate.rs). For prose, code and Chinese that is as good.
// But the most of what comes after the last reply is what a tool put out, and
// a tool puts out logs, tables and JSON: full of numbers and marks, they take
// a token for every 2 bytes or so, and it finds half of them. testdata has
// texts of twenty kinds, each with what the server counted.
func Text(s string) int64 { return (Quarters(s) + 3) / 4 }

// Quarters is Text in quarters of a token, so that nothing is rounded before
// all of it is added up.
func Quarters(s string) int64 {
	var n int64
	for i := 0; i < len(s); {
		c := s[i]
		j := i + 1
		switch {
		case c >= utf8.RuneSelf:
			q, size := other(s[i:])
			n += q
			j = i + size
		case letter(c):
			// A capital goes with the small letters after it, or with the
			// capitals: "HTTP", "Server".
			if isUpper(c) && (j == len(s) || !isLower(s[j])) {
				j = run(s, j, isUpper)
			} else {
				j = run(s, j, isLower)
			}
			n += 4 * (1 + ceil(max(j-i-wordLetters, 0), 4))
		case isDigit(c):
			j = run(s, j, isDigit)
			n += 4 * ceil(j-i, 3)
		case isSpace(c):
			if j = run(s, j, isSpace); j-i > 1 || c != ' ' {
				n += 4
			}
		default:
			j = run(s, j, isMark)
			n += 4 * ceil(j-i, 3)
		}
		i = j
	}
	return n
}

// wordLetters is how long a word may be and still be one token.
const wordLetters = 8

// other is what the character s begins with takes, in quarters, and how many
// bytes it has: one that is not ASCII. The letters of an alphabet are taken
// all at once.
func other(s string) (quarters int64, size int) {
	letters := 0
	for size < len(s) && s[size] >= utf8.RuneSelf {
		r, w := utf8.DecodeRuneInString(s[size:])
		if !spelled(r) {
			if letters > 0 {
				break
			}
			if r > 0xffff && !unicode.Is(unicode.Han, r) {
				return 8, w // an emoji
			}
			return 3, w
		}
		letters++
		size += w
	}
	return 4 * ceil(letters, 4), size
}

// spelled says whether r is of a word that is written with letters, as a
// Russian one is, and not a word, or a syllable, by itself.
func spelled(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsMark(r)) &&
		!unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// run is where the characters of s that are is end, from from on.
func run(s string, from int, is func(byte) bool) int {
	for from < len(s) && is(s[from]) {
		from++
	}
	return from
}

// ceil is n/by, rounded up.
func ceil(n, by int) int64 { return int64((n + by - 1) / by) }

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }
func isUpper(c byte) bool { return 'A' <= c && c <= 'Z' }
func letter(c byte) bool  { return isLower(c) || isUpper(c) }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }
func isSpace(c byte) bool { return c == ' ' || '\t' <= c && c <= '\r' }
func isMark(c byte) bool {
	return c < utf8.RuneSelf && !letter(c) && !isDigit(c) && !isSpace(c)
}
