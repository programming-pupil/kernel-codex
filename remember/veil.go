package remember

import (
	"regexp"

	"github.com/programming-pupil/kernel-codex/execpolicy"
)

// Lesson 117: what a user said yes to is written down, and shown, and there may be a key in it.

// What a name has in it that says that a key follows, and the rest of a word as a shell reads it, quotes and all: a
// password may have a blank in it, and a quote.
const (
	keyName  = `[A-Z0-9_-]*(?:api[_-]?key|token|secret|password|passwd)[A-Z0-9_-]*`
	keyValue = `(?:"(?:[^"\\]|\\.)*"|'[^']*'|\\.|[^\s"'\\])`
)

// Keys in a command, as Codex looks for them (secrets/src/sanitizer.rs, redact_secrets), and
// more that are common in one: --token abc, '--token=a b', and the password of an address.
var keys = []struct {
	like *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)\bBearer[ \t]+[A-Za-z0-9._~+/-]{16,}=*`), "Bearer …"},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`), "…"},
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "…"},
	{regexp.MustCompile(`(?i)'(-*` + keyName + `=)[^']*'` + keyValue + `*`), "'${1}…'"},
	{regexp.MustCompile(`(?i)"(-*` + keyName + `=)(?:[^"\\]|\\.)*"` + keyValue + `*`), "\"${1}…\""},
	{regexp.MustCompile(`(?i)(` + keyName + `=)` + keyValue + `+`), "${1}…"},
	{regexp.MustCompile(`(?i)(` + keyName + `["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s"']+)`), "${1}…"},
	{regexp.MustCompile(`(?i)(--?(?:api[_-]?key|token|secret|password|passwd|otp)\s+)` + keyValue + `+`), "${1}…"},
	{regexp.MustCompile(`(://[^/\s:@]*:)[^/\s@]+@`), "${1}…@"},
}

// keyed says whether there is, among words, what looks like one. A rule with such words is none to keep: it would be one
// more file with the key in it, and one more screen; and the key is another one next month.
func keyed(words []string) bool {
	text := execpolicy.Words(words)
	return Veil(text) != text
}

// Veil is text without what looks like a key in it. There is no promise that it finds all: so
// whole commands are shown only where nothing less would do.
func Veil(text string) string {
	for _, k := range keys {
		text = k.like.ReplaceAllString(text, k.with)
	}
	return text
}
