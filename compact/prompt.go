// Package compact makes a short conversation of a long one. The model reads all
// of it once more, and writes down what whoever goes on needs to know; then that
// summary, and the user's own words, take the place of all that was said.
// Lesson 95.
//
// What a conversation loses that way, it loses for good, so there are two
// questions here, and each has a file. What does the model have to be asked, for
// the summary to have what would be missed (prompt.go)? And is what came back a
// summary (summary.go)? As long as the answer is no, nothing is replaced. What
// the short conversation is made of is in replace.go.
//
// Who asks the model, and when, is the session's business.
//
// Codex does it in core/src/compact.rs.
package compact

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// DefaultPrompt is what the model is asked for.
//
// Codex asks in four lines, for "a handoff summary for another LLM that will
// resume the task". Of ten things gpt-6-luna was asked about afterwards, that
// had kept five to seven, in three tries; this had kept all ten, in three. So had
// Codex's four lines with three sentences more, in two: it is not the headings
// that do it, but asking by name for what was missing. That was always of one
// kind, what had come up in the work and was not the task: which two tests failed
// before it began, what was tried and why it did not work, which file the output
// was in. And it is to be copied exactly, for a number that is rounded is a number
// that is gone.
//
// None of that is a promise. Asked by kcodex itself, as it asks here, the same
// model kept eight to ten of the ten, in five tries, and what it left out was
// another thing each time: the line a problem is in, the file. One sentence more,
// to go through all of it from the start before it writes, changed nothing (eight
// to ten, in three). So the user gets to read what it wrote.
//
// Two sentences are there for what went wrong without them. "Call no tool":
// asked for the facts in more detail, but not told that, the model went on with
// the task instead, two times out of two, and wrote no summary at all. "Nor of a
// turn being stopped": the user had pressed Esc once, early on, and it became a
// rule that the task was not to be gone on with.
const DefaultPrompt = `Stop here: do not go on with the task, and call no tool. This conversation is about to be replaced by what you write now. Whoever goes on with the task has not read it: they get your text, and the latest messages of the user word for word, and nothing else.

Write what they need, under these headings; leave out a heading that has nothing under it.

## Task
What the user wants, as it stands now. Where they changed their mind, only what holds.
## The user's rules
Every limit and wish they stated, also in passing: what must not be touched, what must not be done yet, how things are to be written.
## Done
What was changed, file by file, and how it was checked.
## Half done
What was begun and is not finished: each place still to change, with its file and line. Problems found and not yet dealt with.
## Tried and dropped
What did not work, and why, so that nobody tries it again.
## Facts
What would cost work to find out again, copied exactly: paths, line numbers, numbers, names, commands, error texts, tests that failed before the work began, files that outputs were saved in.
## Next
The one step to take first.

Say nothing of questions that were answered, nor of a turn being stopped: it says nothing of the task. Leave out your instructions, the project's rules and the state of the environment: those they are given anew. Write in the language the user writes in: the user will read it too.`

// Request is what the model is asked.
type Request struct {
	// Prompt is asked in the place of DefaultPrompt, if it is not "": the
	// user's own. Codex's compact_prompt.
	Prompt string
	// Keep is what the user said they want kept above all, in their words; "":
	// they said nothing. Codex takes nothing of the kind; Claude Code does,
	// after /compact.
	Keep string
	// Left is what the conversation before it is without: all of it did not fit the
	// window. Lesson 97.
	Left LeftOut
	// Notes, if not nil, are asked for in the place of a summary. Lesson 109.
	Notes *Notes
}

// Notes are something else to be written of the conversation: it is read whole for that as for
// a summary, by the same models, and what may go wrong is the same.
type Notes struct {
	// Prompt asks for them.
	Prompt string
	// Kind is what the message is that has it.
	Kind fragment.Kind
	// Lacks says what is wrong with a text that came back, "" if they are there.
	Lacks func(text string) string
}

// unread tells the model of what is left out. The marks where it was say how much is
// gone, not what that means for a summary: whoever goes on will not know that there was
// more, unless the summary says so. It does not bring back what is gone. Told so, for a
// conversation without its first 25 items, gpt-6-luna wrote that it had not seen those;
// of twelve questions its two summaries answered five and six, and without a word of it
// five, six and five. So what matters is what Fit leaves in.
const unread = `

This conversation is too long to be read whole, even for this, so you do not have all of it: left out is %s. It says so where that was. It happened all the same, and whoever goes on will not see it either. Do not guess at what it said, and do not write that it was empty, that nothing was wrong there, or that something was not done. Where it matters, write under Half done what has to be looked at again, and with which command or in which file.`

// unreadNotes is the same for Notes, which have other headings.
const unreadNotes = `

This conversation is too long to be read whole, even for this, so you do not have all of it: left out is %s. It says so where that was. It happened all the same. Do not guess at what it said, and do not write that something was not done or not found there; where it matters, say that you have not seen it.`

// Message is the message that asks for it. again is why the reply before was no
// summary, nil the first time.
func (r Request) Message(again *NoSummary) codexapi.Item {
	var b strings.Builder
	if n := r.Notes; n != nil {
		b.WriteString(n.Prompt)
		if r.Left.Any() {
			fmt.Fprintf(&b, unreadNotes, r.Left)
		}
		if again != nil {
			b.WriteString("\n\nYou were asked this before, and what came was not that: " + again.Why + ". Write it now, as text, and do nothing else.")
		}
		return fragment.New(n.Kind, "\n"+b.String()+"\n")
	}
	if r.Prompt != "" {
		b.WriteString(r.Prompt)
	} else {
		b.WriteString(DefaultPrompt)
	}
	if r.Keep != "" {
		b.WriteString("\n\nThe user said what matters most to them here. Give it all the room it needs, whatever else is short:\n" + r.Keep)
	}
	if r.Left.Any() {
		fmt.Fprintf(&b, unread, r.Left)
	}
	if again != nil {
		b.WriteString("\n\nYou were asked this before, and wrote no summary: " + again.Why + ". Write it now, as text, and do nothing else.")
	}
	return fragment.New(fragment.CompactionPrompt, "\n"+b.String()+"\n")
}
