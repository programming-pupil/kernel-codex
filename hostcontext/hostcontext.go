// Package hostcontext is what the program a session runs in brings with what
// the user says: the file that is open in the editor, the ticket the user
// looks at, what the page says. Lesson 82.
//
// Only the program knows whose words these are. A ticket's text and a line of
// the program's own look the same from here, so it has to say; what it does
// not say is taken to be from outside (Context.Trusted). Codex asks the same
// (AdditionalContextKind), without a default.
package hostcontext

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Limit is how much of a Context's Text the model is told, in tokens, at 4
// bytes each: what is over is cut out of the middle. Codex's
// MAX_ADDITIONAL_CONTEXT_VALUE_TOKENS.
const Limit = 1000

// Context is one thing the program brings.
type Context struct {
	// Key names it, for the model and for the next time: small letters,
	// digits and _, a letter first. Another Text under the same Key takes the
	// place of the last one.
	Key string
	// Text is what the model is told of it. "": it is gone, the file closed.
	// The model is told that too, if it was told of it before. A Key that a
	// turn does not bring stays as it was.
	Text string
	// Trusted says that the words are the program's own, to be followed as an
	// instruction: they go in a developer message, which is above what the
	// user says, and later than the administrator's, which it may win over
	// (fragment.ForAdmin). Never for what someone else may have written into.
	// false, the zero value: it is a thing to know of, not to obey. That is
	// said to the model, and is up to the model: gpt-6-luna did as such a text
	// told it, 4 of 4, also where AGENTS.md said otherwise.
	Trusted bool
}

var key = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Check is an error if cs cannot be told as they are: a Key that is no name;
// one kcodex says something under itself, so that a program that takes it from
// elsewhere, a plugin say, cannot be made to speak as the administrator; or
// the same one twice.
func Check(cs []Context) error {
	for i, c := range cs {
		switch {
		case !key.MatchString(c.Key):
			return fmt.Errorf("context %q: the key must match %s", c.Key, key)
		case fragment.Reserved(c.Key):
			return fmt.Errorf("context %q: the key is one kcodex uses itself", c.Key)
		case slices.ContainsFunc(cs[:i], func(o Context) bool { return o.Key == c.Key }):
			return fmt.Errorf("context %q is given twice", c.Key)
		}
	}
	return nil
}

// Tell is what to tell the model of cs after items, which it was sent before:
// what it does not know yet. What it was told last of each is looked for in
// items, so it is right for a session resumed, forked or taken back. cut are
// the keys of those told that were too long.
//
// What is not Trusted is the output of a tool nobody called
// (codexapi.ContextOutput), or, asMessages, a message of the user's between
// marks: for a server that does not take the first.
func Tell(items []codexapi.Item, cs []Context, asMessages bool) (told []codexapi.Item, cut []string) {
	for _, c := range cs {
		if c.Text == "" {
			// Only what a program brought is a program's to take back: a user who
			// wrote the like between the same marks meant what they wrote. Lesson 87.
			if _, how := lastOf(items, c.Key, fragment.IsBrought); how != never && how != gone {
				told = append(told, fragment.HostContextGone(c.Key))
			}
			continue
		}
		// Whoever wrote it, it is what the model read last: what a program brought
		// before that is not what it goes by any more.
		last, how := lastOf(items, c.Key, func(codexapi.Item) bool { return true })
		text := strings.ToValidUTF8(c.Text, "\uFFFD")
		short := excerpt.Middle(text, excerpt.InTokens(Limit))
		as := output
		switch {
		case c.Trusted:
			as = trusted
		case asMessages:
			as = external
		}
		// Told already? As it was told then: it may go another way now.
		if c.Trusted == (how == trusted) && fragment.IsBrought(last) && how != never && how != gone && says(last, how.item(c.Key, short)) {
			continue
		}
		told = append(told, as.item(c.Key, short))
		if short != text {
			cut = append(cut, c.Key)
		}
	}
	return told, cut
}

// InForce are the places in items of what a program brought and has not taken back: of
// each key, where it was told last. "A Key that a turn does not bring stays as it was"
// (Context): so it does when the conversation is made short, and nobody can ask the
// program, for it owes no answer between two turns. What kcodex itself says under such a
// key (fragment.Own) is not among them. Lesson 100.
func InForce(items []codexapi.Item) (at []int) {
	seen := map[string]bool{}
	for i, it := range slices.Backward(items) {
		key, ok := fragment.HostKey(it)
		if !ok || seen[key] || fragment.Own(key) {
			continue
		}
		seen[key] = true
		if gone := fragment.HostContextGone(key); !slices.ContainsFunc(items[i+1:], func(o codexapi.Item) bool { return says(o, gone) }) {
			at = append(at, i)
		}
	}
	slices.Reverse(at)
	return at
}

// Lost are the keys of what was in force in before and nobody finds in after, a shorter
// conversation: there was no room for it (compact.Replace). Tell looks in what the model
// was sent, so the program that brings it again has it told again. Lesson 100.
func Lost(before, after []codexapi.Item) (keys []string) {
	has := map[string]bool{}
	for _, i := range InForce(after) {
		key, _ := fragment.HostKey(after[i])
		has[key] = true
	}
	for _, i := range InForce(before) {
		if key, _ := fragment.HostKey(before[i]); !has[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

// Untrusted is text as Tell brings what is not Trusted, whatever was told before:
// for what kcodex brings so itself (fragment.StartedEarlier). Lesson 99.
func Untrusted(key, text string, asMessages bool) codexapi.Item {
	if asMessages {
		return external.item(key, text)
	}
	return output.item(key, text)
}

// form is how something was told.
type form int

const (
	never form = iota
	output
	external
	trusted
	gone
)

func (f form) item(key, text string) codexapi.Item {
	switch f {
	case external:
		return fragment.HostContext(key, text, false)
	case trusted:
		return fragment.HostContext(key, text, true)
	}
	return codexapi.ContextOutput(key, text)
}

// lastOf is the last item that tells of key, of those that count, and how it
// does.
func lastOf(items []codexapi.Item, key string, counts func(codexapi.Item) bool) (codexapi.Item, form) {
	forGone := fragment.HostContextGone(key)
	for _, it := range slices.Backward(items) {
		switch {
		case it.IsContextOutput():
			if it.Namespace == codexapi.ContextNamespace && it.Name == key {
				return it, output
			}
		case says(it, forGone):
			return it, gone
		case !counts(it):
		case fragment.IsHostContext(it, key, false):
			return it, external
		case fragment.IsHostContext(it, key, true):
			return it, trusted
		}
	}
	return codexapi.Item{}, never
}

// says is whether a and b say the same, in the same voice.
func says(a, b codexapi.Item) bool {
	return a.Type == b.Type && a.Role == b.Role && a.Output == b.Output &&
		slices.EqualFunc(a.Content, b.Content, func(p, q codexapi.ContentPart) bool { return p.Type == q.Type && p.Text == q.Text })
}
