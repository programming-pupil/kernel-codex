package codemode

import (
	"cmp"
	"context"
	"io"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Script is one run of a piece of JavaScript.
type Script struct {
	// Source is what the model wrote: the body of an async function, in
	// strict mode. await works in it, and so does return.
	Source string
	// Tools are what it may call, as functions of the object tools.
	Tools []Tool
	// Limits is what it may use up; a field left at 0 is DefaultLimits'.
	Limits Limits
	// Store is what it finds of earlier scripts, and leaves for later ones
	// (Lesson 73); nil: nothing, and nobody.
	Store *Store
	// Notify gets what the script says with notify() while nobody waits for
	// it: whoever waits (Cell.Wait) gets it with what the script shows. nil:
	// it is always shown. The script stands still until it returns. Lesson 73.
	Notify func(text string)
	// Host gives the script a process of its own: it can take what it will
	// there, and die of it. nil: it runs in this process, and one that gets
	// the better of the engine ends this program. Lesson 74.
	Host *Host
	// Log, if not nil, gets all the text the script shows, a line end between
	// one text() and the next, none of it left out. It is written to while the
	// script stands still; its errors are not looked at. Lesson 92.
	Log io.Writer
	// Wash has the text the script shows washed (package wash), but for Log's:
	// mostly it is what a command wrote. Lesson 93.
	Wash bool
}

// Outcome is what came of a script.
type Outcome struct {
	// Shown is what it gave text() and image(), in order, and last what it
	// returned, if anything: all the model gets to read of it.
	Shown []codexapi.ContentPart
	// Omitted is how many bytes of text it showed beyond Limits.Shown. They
	// are not in Shown, where a line says so: what is, is the start and the
	// end (Lesson 72). Unkept is how many pictures are not, beyond twenty.
	Omitted, Unkept int
	// Washed says that Shown is not what it gave text(), to the byte (Script.Wash),
	// and Colored that some of that was in color. Lesson 93.
	Washed, Colored bool
	// Calls are the calls it made, in order.
	Calls []Called
	// Unseen are the errors nobody looked at: a call that failed, or
	// something thrown in an async function, that the script neither
	// awaited nor caught.
	Unseen []string
	// Stored is what it stored, the last value of each key; Missed are the
	// keys it looked for that have nothing. Lesson 73.
	Stored []Stored
	Missed []string
	// Quiet is how many times it said something with notify() that did not go
	// out at once, beyond twenty: it is in Shown. Lesson 73.
	Quiet int
	// Err says why it did not get to its end; nil: it did, or called
	// exit(). A *ScriptError is the script's own fault, ctx's error the
	// caller's doing, any other a limit.
	Err error
}

// ScriptError is an error in the script, or one it threw and did not
// catch: the words, and the lines of the script it went through, for
// whoever is to put it right.
type ScriptError struct {
	Message string
	Lines   []string // "at line 3, column 7", the innermost first
}

func (e *ScriptError) Error() string {
	return strings.Join(append([]string{e.Message}, e.Lines...), "\n    ")
}

// Run runs s until it is over, one of its limits is reached, or ctx ends.
// It never fails: what went wrong is in the Outcome, with what the script
// had shown by then.
//
// Every call the script made is over when Run returns: one it did not wait
// for runs to its end all the same, and its Called says Late. Killed half
// way, it would leave who knows what behind. Only ctx stops the calls.
//
// The script runs in a goroutine of its own. If it does not stop when it
// is told to, Run returns without it: it is in a function of the
// language's, say a regular expression that tries every way there is, and
// goes on by itself until that returns. What it does then goes nowhere.
func Run(ctx context.Context, s Script) Outcome {
	c := Start(ctx, s)
	<-c.over
	out, _ := c.Take()
	return out
}

func (l Limits) orDefault() Limits {
	d := DefaultLimits
	return Limits{Busy: cmp.Or(l.Busy, d.Busy), Memory: cmp.Or(l.Memory, d.Memory), Depth: cmp.Or(l.Depth, d.Depth),
		Calls: cmp.Or(l.Calls, d.Calls), Shown: cmp.Or(l.Shown, d.Shown)}
}
