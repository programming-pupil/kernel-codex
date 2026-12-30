package codexapi

import (
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Lesson 15: an error may say when to try again. Over HTTP the server
// says it in a Retry-After header; inside a stream, among the error's own
// headers, or, for a rate limit, in so many words in its message.

// ParseRetryAfter reads a Retry-After value received at now: a number of
// seconds, or an HTTP date. It returns the time the value names, and false
// if it is neither. A date already past names now. Codex reads the header
// the same two ways, and keeps the time it names, not the delay, so the
// wait does not start over when the error is passed on (RetryAfter in
// http-client/src/retry_after.rs).
func ParseRetryAfter(value string, now time.Time) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	if strings.Trim(value, "0123456789") == "" {
		secs, err := strconv.ParseInt(value, 10, 64)
		if err != nil || secs > math.MaxInt64/int64(time.Second) {
			return time.Time{}, false
		}
		return now.Add(time.Duration(secs) * time.Second), true
	}
	at, err := http.ParseTime(value)
	if err != nil {
		return time.Time{}, false
	}
	if at.Before(now) {
		return now, true
	}
	return at, true
}

// tryAgainIn finds the wait a rate limit's message names: "Please try
// again in 11.054s", "Try again in 1 second", "try again in 500ms". It is
// Codex's pattern (rate_limit_regex in codex-api/src/sse/
// responses_error.rs).
var tryAgainIn = regexp.MustCompile(`(?i)try again in\s*(\d+(?:\.\d+)?)\s*(s|ms|seconds?)`)

// adviceIn says when a stream's error, received at now, says to try
// again, reading as Codex does (parse_failed_response): a Retry-After
// among the headers first, the first that parses; then, for a rate limit
// only, the message. Zero if it does not say. The stream's own status says
// nothing here: it was 200 OK long before the error came.
func adviceIn(code, message string, now time.Time, headers ...map[string]any) time.Time {
	for _, h := range headers {
		for k, v := range h {
			if !strings.EqualFold(k, "Retry-After") {
				continue
			}
			var value string
			switch v := v.(type) {
			case string:
				value = v
			case float64: // a number, as JSON has it
				value = strconv.FormatFloat(v, 'f', -1, 64)
			}
			if at, ok := ParseRetryAfter(value, now); ok {
				return at
			}
		}
	}
	if code != "rate_limit_exceeded" && code != "slow_down" {
		return time.Time{}
	}
	m := tryAgainIn.FindStringSubmatch(message)
	if m == nil {
		return time.Time{}
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v > math.MaxInt64/float64(time.Second) {
		return time.Time{}
	}
	if strings.EqualFold(m[2], "ms") {
		return now.Add(time.Duration(v) * time.Millisecond)
	}
	return now.Add(time.Duration(v * float64(time.Second)))
}

// parseMillis reads a retry-after-ms value. Lesson 90.
func parseMillis(value string) (time.Duration, bool) {
	ms, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || !(ms >= 0) || ms > math.MaxInt64/float64(time.Millisecond) {
		return 0, false
	}
	return time.Duration(ms * float64(time.Millisecond)), true
}

// overLimit finds the two numbers in a rate limit's message: "Limit 30000,
// Used 22999, Requested 12528" (from Codex's tests of tryAgainIn), and the same
// without the middle one.
var overLimit = regexp.MustCompile(`(?i)\blimit:?\s+(\d[\d,]*).*?\brequested:?\s+(\d[\d,]*)`)

// OverLimit reports whether a rate limit's message says that the request asked
// for more, all by itself, than there ever is: 45,000 tokens where a minute has
// 30,000. Such a request can be sent again forever. Lesson 90.
func OverLimit(message string) (asked, limit int64, ok bool) {
	m := overLimit.FindStringSubmatch(message)
	if m == nil {
		return 0, 0, false
	}
	number := func(s string) int64 {
		n, _ := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
		return n
	}
	limit, asked = number(m[1]), number(m[2])
	return asked, limit, limit > 0 && asked > limit
}
