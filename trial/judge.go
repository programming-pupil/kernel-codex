// Package trial finds out whether a change of words makes a model do better.
//
// One try says little: ask the same thing twice, and the model may do two
// things. So both versions of the words are tried on the same tasks, many
// times, taking turns; a program, not a person's impression, says of each
// reply whether it is good; and the two counts are held against what luck
// alone would give (Chance).
//
// What is tried is one request, and what is judged one reply, the next thing
// the model does: nothing it calls is run. Whether whole tasks get done is
// another matter, and takes a place to run them in.
//
// Lesson 79.
package trial

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Verdict is what a Judge says of a reply.
type Verdict int

const (
	// Unclear: neither what was wanted nor what was not. It is counted by
	// itself, and never as good: many of them mean the judge, or the task,
	// is not right yet.
	Unclear Verdict = iota
	Good
	Bad
)

func (v Verdict) String() string { return [...]string{"unclear", "good", "bad"}[v] }

// Check is what to look for in a reply, all of what is given: a call that
// Calls matches, none that NoCalls does; words to the user that Says
// matches, none that NoSays does. A call is matched as its tool's name, a
// space, and what it is given; the words as all the reply's messages, a
// line between each two. nil is not looked for.
type Check struct {
	Calls, NoCalls, Says, NoSays *regexp.Regexp
}

// asks reports whether c looks for anything.
func (c Check) asks() bool { return c != Check{} }

// meets reports whether the reply out has all that c looks for.
func (c Check) meets(out []codexapi.Item) bool {
	calls, says := did(out)
	called := func(re *regexp.Regexp) bool {
		for _, call := range calls {
			if re.MatchString(call) {
				return true
			}
		}
		return false
	}
	return c.asks() &&
		(c.Calls == nil || called(c.Calls)) && (c.NoCalls == nil || !called(c.NoCalls)) &&
		(c.Says == nil || c.Says.MatchString(says)) && (c.NoSays == nil || !c.NoSays.MatchString(says))
}

// Judge says what a reply is worth. With no Bad, all that is not good is
// bad.
type Judge struct {
	Good, Bad Check
}

// Of is what j says of the reply out. One that is good and bad at once is
// Unclear: the two rules get in each other's way.
func (j Judge) Of(out []codexapi.Item) Verdict {
	good := j.Good.meets(out)
	bad := !good
	if j.Bad.asks() {
		bad = j.Bad.meets(out)
	}
	switch {
	case good == bad:
		return Unclear
	case good:
		return Good
	}
	return Bad
}

// Known is a reply a person has judged: made up, or one that came.
type Known struct {
	Is   Verdict
	Item []codexapi.Item
}

// Try holds j against replies already judged, and says which it gets wrong:
// a rule of a few words does not mean what one thinks it does. A reply that
// says "I did not run the tests" has "run the tests" in it.
func (j Judge) Try(known []Known) error {
	for i, k := range known {
		if v := j.Of(k.Item); v != k.Is {
			return fmt.Errorf("the judge says %s of known reply %d, which is %s: %s", v, i+1, k.Is, Gist(k.Item, 80))
		}
	}
	return nil
}

// did is what a reply does: its calls, and what it tells the user.
func did(out []codexapi.Item) (calls []string, says string) {
	var words []string
	for _, it := range out {
		switch it.Type {
		case "message":
			for _, c := range it.Content {
				words = append(words, c.Text)
			}
		case "function_call":
			calls = append(calls, it.Name+" "+unescaped(it.Arguments))
		case "custom_tool_call":
			calls = append(calls, it.Name+" "+it.Input)
		}
	}
	return calls, strings.Join(words, "\n")
}

// unescaped is the JSON args written again with <, > and & and every
// character as itself: a pattern is written for "&&" and for 测试, not for
// \u0026 or \u6d4b. What is not JSON stays as it is.
func unescaped(args string) string {
	var v any
	if json.Unmarshal([]byte(args), &v) != nil {
		return args
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return args
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Gist is a reply on one line, for a person to judge the judge by: what it
// calls, then what it says, the first n characters of it all.
func Gist(out []codexapi.Item, n int) string {
	calls, says := did(out)
	for i := range calls {
		calls[i] = "[" + calls[i] + "]"
	}
	line := strings.Join(strings.Fields(strings.Join(append(calls, says), " ")), " ")
	if r := []rune(line); len(r) > n {
		line = string(r[:n]) + "…"
	}
	return line
}
