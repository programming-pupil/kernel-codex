package threadstore

import (
	"regexp"
	"strings"
	"testing"
)

// TestExcerpt: SnippetBefore characters before the term, SnippetAfter
// after it, counted in characters, not bytes; spaces made one; "..."
// where text goes on.
func TestExcerpt(t *testing.T) {
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta("match"))
	for _, c := range []struct{ text, want string }{
		{strings.Repeat("b", 100) + "MATCH" + strings.Repeat("a", 200),
			"... " + strings.Repeat("b", SnippetBefore) + "MATCH" + strings.Repeat("a", SnippetAfter) + " ..."},
		{strings.Repeat("前", 60) + "match" + strings.Repeat("后", 10),
			"... " + strings.Repeat("前", SnippetBefore) + "match" + strings.Repeat("后", 10)},
		{"a  b\n\tmatch   c", "a b match c"},
		{"no term", ""},
	} {
		got, ok := excerpt(c.text, re)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("excerpt(%.20q...) = %q, %v\nwant %q", c.text, got, ok, c.want)
		}
	}
}

// TestFoldContains: each way of looking finds what the regexp (?i) finds.
func TestFoldContains(t *testing.T) {
	for _, c := range []struct {
		term, in string
		want     bool
	}{
		{"Login", `{"text":"the LOGIN page"}`, true},
		{"login", `{"text":"the lOgIn page"}`, true},
		{"login", `{"text":"the log in page"}`, false},
		{"配置文件", `{"text":"改配置文件"}`, true},
		{"42", `{"n":420}`, true},
		{"Äpfel", `{"text":"äPFEL und Birnen"}`, true},
		{`\"hello\"`, `{"text":"say \"HELLO\""}`, true},
	} {
		re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(c.term))
		if got := foldContains(c.term)([]byte(c.in)); got != c.want || re.MatchString(c.in) != c.want {
			t.Errorf("foldContains(%q)(%q) = %v, regexp %v; want %v", c.term, c.in, got, re.MatchString(c.in), c.want)
		}
	}
}
