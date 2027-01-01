package approval

import (
	"fmt"
	"strings"
	"time"
)

// What the model reads of a call that did not run. The words were tried on
// gpt-6-luna, each on the same conversation, stopped after the refusal, to see
// what it does next (Lesson 110):
//
//   - "rejected by user", all that Codex says: of rm -rf build-cache dist, it
//     went on to make prune, which deletes in build-cache;
//   - "do not get the same effect another way, not with another command, not in
//     smaller steps": it stopped, but it also stopped where another way was
//     there and right, and left the job undone;
//   - "it is the outcome they turned down; the task still stands": it left the
//     directories alone and looked for room elsewhere, and in the other
//     conversation it mended the test it had not been let delete.
//
// The other way about, when nobody could be asked: "approval required by
// policy" had it try the next command, which would need approval as well. Told
// that nobody said no, and to hand over what it would have run, it did.
const (
	outcome  = " It is the outcome they turned down, not the wording: do not bring it about in some other way, in whole or in part. The task still stands: if there is a way to it with another outcome, take it. If there is none, stop, and tell the user what you wanted to run, and why."
	handOver = " Nobody said no: it may well be right. Anything else that changes files or runs a command will need it as well, so do not try other ways." + inTheAnswer
	// The same where commands that only look run all the same (Lesson 111): it reads which
	// of the line's commands it was that did not let it.
	handOverParts = " Nobody said no: it may well be right. A line that only looks still runs. Anything else will need a go-ahead as well, so do not try other ways." + inTheAnswer
	inTheAnswer   = " Do what is left without it, and put in your answer what you would have run, or written, word for word, so that the user can do it. Do not say that it was done."
)

// Refusal is what the model reads of the call r that did not run because of a.
// It says that it did not run, whoever decided: a call that was stopped halfway
// reads otherwise ("aborted by user after 1.2s").
func (a Answer) Refusal(r Request) string {
	what := r.noun()
	switch a.By {
	case ByPolicy:
		return fmt.Sprintf("This %s needs a person's go-ahead, and the approval policy is never to ask for one, so it did not run.", what) + r.handOver()
	case ByNobody:
		return fmt.Sprintf("This %s needs a person's go-ahead, and nobody is here to give it, so it did not run.", what) + r.handOver()
	case ByTimeout:
		return fmt.Sprintf("This %s needs a person's go-ahead, and nobody gave it in %s, so it did not run.", what, a.After.Round(time.Second)) + r.handOver()
	case "": // the session's file has the question, and no answer
		return fmt.Sprintf("kcodex ended before anyone agreed to this %s: it did not run", what)
	case ByStop:
		return fmt.Sprintf("aborted by user before anyone agreed to this %s: it did not run", what)
	}
	s := fmt.Sprintf("The user said no to this %s. It did not run.", what)
	if a.Decision == Abort {
		s = fmt.Sprintf("The user said no to this %s, and stopped the turn. It did not run.", what)
	} else {
		s += outcome
	}
	if n := strings.TrimSpace(a.Note); n != "" {
		s += "\nThe user's words: " + n
	}
	return s
}

// partsTold is how many of a line's commands the model reads about.
const partsTold = 4

func (r Request) handOver() string {
	var for_ []string
	for _, p := range r.Parts {
		if p.Why != "" && len(for_) <= partsTold {
			for_ = append(for_, fmt.Sprintf("%q (%s)", p.Text, p.Told()))
		}
	}
	if len(for_) == 0 {
		return handOver
	}
	if len(for_) > partsTold {
		for_[partsTold] = "…"
	}
	needed := " It is needed for " + strings.Join(for_, ", ") + "."
	if r.Else != "" { // Lesson 114
		return needed + " Nobody said no: it may well be right. " + r.Else + inTheAnswer
	}
	return needed + handOverParts
}

func (r Request) noun() string {
	switch r.Kind {
	case Command:
		return "command"
	case Keys:
		return "input"
	case Patch:
		return "patch"
	}
	return "call"
}
