package main

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/engine"
)

// Lesson 108: what exec says of a session that goes on with another provider.

// moved says where the session goes on, and what becomes of it there.
func moved(ev engine.Moved) string {
	s := fmt.Sprintf("the session goes on with %s, from %s.", ev.To, ev.From)
	if ev.Rewritten.Kinds() != 0 {
		s += " In words that " + ev.To + " knows: " + ev.Rewritten.String() + "."
	}
	var not []string
	if ev.Thoughts > 0 {
		not = append(not, plural(ev.Thoughts, "thought"))
	}
	if ev.Lookups > 0 {
		not = append(not, dialect.Tally{dialect.ToolSearches: ev.Lookups}.String())
	}
	if len(not) > 0 {
		s += " Not sent: " + strings.Join(not, ", ") + "."
	}
	return s + " The session itself stays as it is"
}

// notRead says what the server does not know, in the server's words, and what is done about it.
func notRead(ev engine.NotRead) string {
	what := cmp.Or(dialect.Tally{ev.Kind: ev.N}.String(), "among the tools")
	done := "put into words it knows"
	if ev.Kind == dialect.PlainThoughts {
		done = "left out"
	}
	return fmt.Sprintf("the server does not know %s (%v): %s, %s, and asked again", ev.Kind, ev.Err, done, what)
}
