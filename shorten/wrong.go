package shorten

import "strings"

// wrong says whether line speaks of something that went wrong: whether one of these words is
// in it, large or small, and not as a part of another ("error_code" is none). Every old
// result is gone through before every request, so it is a loop, and not a regexp, which
// takes ten times as long.
func wrong(line string) bool {
	var buf [longest]byte
	before, ascii := "", true // the word right before, if one of firsts
	for i := 0; i < len(line); {
		c := line[i]
		if !inWord(c) {
			if c >= 0x80 {
				ascii = false
			}
			if c != ' ' || i+1 < len(line) && line[i+1] == ' ' {
				before = ""
			}
			i++
			continue
		}
		start := i
		for i < len(line) && inWord(line[i]) {
			i++
		}
		if i-start > longest {
			before = ""
			continue
		}
		word := buf[:i-start]
		for k := range word {
			if word[k] = line[start+k]; 'A' <= word[k] && word[k] <= 'Z' {
				word[k] += 'a' - 'A'
			}
		}
		if words[string(word)] || before != "" && seconds[before] == string(word) {
			return true
		}
		before = firsts[string(word)]
	}
	if ascii {
		return false
	}
	for _, w := range chinese {
		if strings.Contains(line, w) {
			return true
		}
	}
	return false
}

const longest = len("exception")

var (
	words = map[string]bool{"fail": true, "fails": true, "failed": true, "failure": true, "failures": true, "failing": true,
		"error": true, "errors": true, "exception": true, "traceback": true, "panic": true, "panicked": true, "fatal": true,
		"denied": true, "refused": true, "timeout": true, "warning": true, "warnings": true}
	// Two words: the first by itself, and what has to come after it.
	firsts  = map[string]string{"timed": "timed", "not": "not", "no": "no"}
	seconds = map[string]string{"timed": "out", "not": "found", "no": "such"}
	chinese = []string{"失败", "错误", "报错", "异常", "超时", "拒绝"}
)

func inWord(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}
