package toolsearch

import (
	"strings"
	"unicode"
)

// A search compares words, so what counts as one word decides what is
// found. In the names of tools many words are written as one: get_order,
// getOrder. Cut there, a search for "order" finds both, and one for the
// name finds the words of it. Codex cuts at neither: its library splits
// text where Unicode says words end, and an underscore is inside a word
// there. For the tools of a host program it adds the name with spaces for
// underscores to what is searched; for those of MCP servers it does not
// (core/src/tools/handlers/mcp.rs).

// Words are the words of s, as the index and the queries have them: cut at
// all that is no letter or digit, and at the capitals inside a word; in
// small letters, the endings off (stem), without the words that say
// nothing (stop). Chinese and Japanese are written without spaces: there
// each two characters in a row are a word, 退款单 is 退款 and 款单, which
// needs no dictionary and is the same for the text and the query.
func Words(s string) []string {
	var out []string
	var word []rune // the letters and digits since the last cut
	var han []rune  // the same, of a script without spaces
	flush := func() {
		if len(word) > 0 {
			if w := strings.ToLower(string(word)); !stop[w] {
				out = append(out, stem(w))
			}
			word = word[:0]
		}
		if len(han) == 1 {
			out = append(out, string(han))
		}
		for i := 0; i+1 < len(han); i++ {
			out = append(out, string(han[i:i+2]))
		}
		han = han[:0]
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r == 'ー': // the long mark is of no script
			if len(word) > 0 {
				flush()
			}
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			if len(han) > 0 || len(word) > 0 && capital(rs, i) {
				flush()
			}
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

// capital says whether a word begins at rs[i], inside what is written as
// one: at the O of getOrder, and at the S of HTTPServer.
func capital(rs []rune, i int) bool {
	if !unicode.IsUpper(rs[i]) {
		return false
	}
	return !unicode.IsUpper(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1])
}

// stop are words so common in descriptions that a match says nothing.
// "Get" is not one: what gets an order is not what cancels it.
var stop = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("a an and are as at be been but by do does for from has have how if in into is it its " +
		"me my no not of on or our so such than that the their them then there these they this those to us was we were what " +
		"when where which who whom whose will with would you your") {
		m[w] = true
	}
	return m
}()

// stem takes the ending off an English word, so that refunds, refunded and
// refunding are the word refund: what is left need not be a word (invoice
// is invoic), only the same for all of them. A few rules, not a dictionary:
// it leaves went and go apart. Codex's library has the Snowball stemmer,
// which knows more endings (-ation, -ment, -ly).
func stem(w string) string {
	for _, c := range w {
		if c > unicode.MaxASCII {
			return w // not English
		}
	}
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"): // deliveries, delivery
		w = w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "xes"), strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"):
		w = w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is"):
		w = w[:len(w)-1]
	}
	for _, end := range []string{"ing", "ed"} {
		if rest, ok := strings.CutSuffix(w, end); ok && len(rest) > 2 && strings.ContainsAny(rest, "aeiouy") {
			w = rest
			if n := len(w); w[n-1] == w[n-2] && !strings.ContainsRune("lsz", rune(w[n-1])) { // shipp-ed, but bill-ing
				w = w[:n-1]
			}
			break
		}
	}
	if n := len(w); n > 5 && strings.HasSuffix(w, "ll") { // cancell-ed; bill, sell and small keep both
		w = w[:n-1]
	}
	if len(w) > 3 {
		w = strings.TrimSuffix(w, "e") // invoice, as invoic-ing
	}
	if len(w) > 3 && strings.HasSuffix(w, "y") {
		w = w[:len(w)-1] + "i" // delivery, as deliveri-ed
	}
	return w
}
