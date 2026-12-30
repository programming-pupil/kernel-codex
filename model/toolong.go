package model

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 97: the server says that a request is too long. Sent again it is as long
// as before, so Classify calls that Fatal. It is not: a shorter one goes through, and
// kcodex can make one. For that it has to be known from every other thing that is
// wrong with a request.

// TooLong is what a server that found a request too long said of it.
type TooLong struct {
	// Limit is how many tokens the model takes, and Had how many the server counted
	// in the request, by its own count; 0: it did not say. OpenAI does not ("Your
	// input exceeds the context window of this model"); vLLM and llama.cpp do.
	Limit, Had int64
	// Bytes: not the tokens are too many, but the bytes of the body, for the server
	// or for a proxy before it. It is pictures, as a rule: in base64, eight of them
	// were 92% of a request and less than 1% of the window (openai/codex#41338).
	Bytes bool
}

// AsTooLong says whether err means that the request was too long, and what the server
// said of it.
//
// OpenAI has a code for it, and Codex goes by that alone (codex-api/src/error.rs). A
// server that speaks the same protocol need not have it: vLLM says it in a sentence,
// with a 400 that could be anything. Codex shows such a sentence to the user, once a
// turn, and never compacts for it.
func AsTooLong(err error) (TooLong, bool) {
	var code, kind, message string
	var status int
	var ae *codexapi.APIError
	var se *codexapi.StreamError
	switch {
	case errors.As(err, &ae):
		status, code, kind, message = ae.StatusCode, ae.Code, ae.Type, ae.Message
	case errors.As(err, &se):
		code, message = se.Code, se.Message
	default:
		return TooLong{}, false
	}
	if status == http.StatusTooManyRequests || code == "rate_limit_exceeded" {
		return TooLong{}, false // too many for a minute, not for the model (Lesson 90)
	}
	// The size of the body first: some gateways put the code of the other on it.
	if status == http.StatusRequestEntityTooLarge || bodyTooLarge.MatchString(message) {
		return TooLong{Bytes: true}, true
	}
	if !tooLongCodes[code] && !tooLongCodes[kind] && !windowExceeded.MatchString(message) {
		return TooLong{}, false
	}
	t := TooLong{Limit: number(theLimit, message), Had: number(itHad, message)}
	if t.Had <= t.Limit { // vLLM: it is more than what the reply leaves of the limit
		t.Had = 0
	}
	return t, true
}

// tooLongCodes are the codes, and the types, that say it.
var tooLongCodes = map[string]bool{
	"context_length_exceeded":   true, // OpenAI
	"exceed_context_size_error": true, // llama.cpp: a type
}

// The sentences of servers that have no code for it. These are vLLM's, llama.cpp's
// and OpenAI's. There are dozens more: opencode has a list (packages/ai/src/
// provider-error.ts). One that is not known here is shown to the user, as before.
var (
	windowExceeded = regexp.MustCompile(`(?i)maximum context length is \d+ tokens|exceeds the available context size|exceeds the context window`)
	theLimit       = regexp.MustCompile(`(?i)maximum context length is (\d+) tokens|available context size \((\d+) tokens\)`)
	itHad          = regexp.MustCompile(`(?i)contains (?:at least )?(\d+) input tokens|request \((\d+) tokens\)`)
	bodyTooLarge   = regexp.MustCompile(`(?i)request (?:entity|body|size)? ?(?:is )?too large|(?:body|message|request) size exceeds`)
)

// number is the number that re finds in s, 0 if none.
func number(re *regexp.Regexp, s string) int64 {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.Join(m[1:], ""), 10, 64) // one of the groups
	return n
}

// CutShort reports whether err says that the reply ended because there was no room for
// more of it: it came to the most it may have, or to the end of the window. Lesson 97.
func CutShort(err error) bool {
	var se *codexapi.StreamError
	return errors.As(err, &se) && se.Event == "response.incomplete" && se.Code == "max_output_tokens"
}
