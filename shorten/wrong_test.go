package shorten

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

// TestWrong: the loop finds what this finds.
func TestWrong(t *testing.T) {
	re := regexp.MustCompile(`(?i)\b(?:fail(?:s|ed|ure|ures|ing)?|errors?|panic(?:ked)?|fatal|denied|refused|timed out|timeout|exception|traceback|warnings?|not found|no such)\b|失败|错误|报错|异常|超时|拒绝`)
	pieces := []string{"fail", "Failed", "failure", "ERRORS", "error", "panicked", "fatal", "denied", "refused", "timed", "Timed", "out", "timeout", "Exception", "exceptions", "Traceback", "warning", "NOT", "not", "found", "no", "No", "such", "such_a",
		"ok", "foundation", "_", "_code", "1", " ", " ", " ", " ", "  ", "\t", ":", "-", ".", "é", "失败", "失", "败", "超时", "拒绝", "\xff"}
	r := rand.New(rand.NewPCG(1, 101))
	found := 0
	for range 200_000 {
		var b strings.Builder
		for range 1 + r.IntN(6) {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		line := b.String()
		if want := re.MatchString(line); wrong(line) != want {
			t.Fatalf("%q: %v, want %v", line, !want, want)
		} else if want {
			found++
		}
	}
	if found < 50_000 || found > 150_000 {
		t.Errorf("%d lines of 200,000 speak of something wrong: the test tells little", found)
	}
}
