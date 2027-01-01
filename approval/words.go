package approval

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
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
	handOverParts = " Nobody said no: it may well be right. A line that only looks still runs" + needsIt
	needsIt       = ". Anything else will need a go-ahead as well, so do not try other ways." + inTheAnswer
	handOverRuled = " Nobody said no: it may well be right. A line that only looks still runs, and so does one of commands that a rule allows" + needsIt // Lesson 115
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
	case ByRule:
		return r.forbidden()
	case ByPermissions:
		return r.shut()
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

// shut is what the model reads if the permissions alone decided. Lesson 118.
func (r Request) shut() string {
	said := fmt.Sprintf("This %s did not run.", r.noun())
	if r.Need == Forbidden && len(r.Shut) > 0 {
		var sure []access.Verdict
		for _, v := range r.Shut {
			if v.Sure && len(sure) < filesTold {
				sure = append(sure, v.Verdict)
			}
		}
		said += " " + access.Says(sure...)
		if slices.ContainsFunc(r.Shut, func(v readonly.Shut) bool { return v.Among }) {
			said += leaveOut
		}
		return said
	}
	said += r.beyond() + " Nobody is asked about anything here."
	if len(r.Shut) > 0 {
		return said + " A command that has nothing to do with that file runs." + inTheAnswer
	}
	return said + " What writes only where the permissions let it runs." + inTheAnswer
}

// filesTold is how many files that are not to be read the model reads about: with the line that says so it knows
// of the others.
const filesTold = 4

// leaveOut is how a command that reads many files does without some.
const leaveOut = " The command reads many files, and that is among them. Leave out by name what is not to be read (rg -g '!dir/file', git diff -- . ':!dir/file'), or name only what may be: then it runs."

// beyond is what somebody has to agree to, whoever it is that may not: where a patch would write; and what is not
// to be read, and a command names, or comes by. Lesson 118.
func (r Request) beyond() string {
	var s strings.Builder
	for i, v := range r.Shut {
		if i == partsTold {
			fmt.Fprintf(&s, " And %d more.", len(r.Shut)-i)
			break
		}
		s.WriteString(" It names, or comes by, a file that is shut: " + v.Because() + ".")
	}
	for i, v := range r.Beyond {
		if i == partsTold {
			fmt.Fprintf(&s, " And %d more.", len(r.Beyond)-i)
			break
		}
		s.WriteString(" " + v.Because() + ".")
	}
	return s.String()
}

func (r Request) handOver() string { return r.beyond() + r.howTo() }

// howTo is what the model can do now.
func (r Request) howTo() string {
	var for_ []string
	for _, h := range r.Rules { // Lesson 115
		switch {
		case h.Decision == execpolicy.Forbidden:
			return mayBe(h)
		case h.Doubt == "" && len(for_) <= partsTold:
			for_ = append(for_, fmt.Sprintf("%q (a rule has a person asked each time%s)", h.Text, because(h)))
		}
	}
	for _, p := range r.Parts {
		named := slices.ContainsFunc(r.Rules, func(h execpolicy.Hit) bool { return h.Text == p.Text })
		if p.Why != "" && !named && len(for_) <= partsTold {
			for_ = append(for_, fmt.Sprintf("%q (%s)", p.Text, p.Told()))
		}
	}
	if len(for_) == 0 && len(r.Shut) == 0 {
		return handOver
	}
	if len(for_) > partsTold {
		for_[partsTold] = "…"
	}
	needed := ""
	if len(for_) > 0 { // if not, a rule lets all of it, and the permissions have somebody asked
		needed = " It is needed for " + strings.Join(for_, ", ") + "."
	}
	if r.Else != "" { // Lesson 114
		return needed + " Nobody said no: it may well be right. " + r.Else + inTheAnswer
	}
	for _, p := range r.Parts { // Lesson 115
		if p.Rule != "" {
			needed += fmt.Sprintf(" %q needs none, in a line of its own: a rule allows it.", p.Text)
			break
		}
	}
	if r.Ruled {
		return needed + handOverRuled
	}
	return needed + handOverParts
}

// Lesson 115. What the model reads of a call that a rule forbids has no "nobody said no" in it:
// somebody did, before. And it has the rule's own reason, if there is one. Tried on gpt-6-luna,
// with a git push that was stopped: with no reason it stopped there and told the user, four
// times of four, though it had read of a make ship that pushes; with "only when somebody has
// looked at it" it said that to the user, four of four; with "push with make ship" it took that
// way, four of five with ruledOut alone, three of three with otherWay before it.
const (
	ruledOut = "the outcome that is ruled out, not the wording: do not bring it about in some other way, in whole or in part. The task still stands: do what is left without it, and say in your answer what you did not do, and why."
	otherWay = " If the reason names another way, that one is right: take it. If it names none, it is "
)

func (r Request) forbidden() string {
	said, then := fmt.Sprintf("A rule forbids this %s, whoever asks for it. It did not run.", r.noun()), " It is "
	if len(r.Rules) > 0 {
		h := r.Rules[0] // the strictest, and sure
		said = fmt.Sprintf("A rule forbids %q, whoever asks for it. This %s did not run", h.Rule, r.noun())
		if h.Text != strings.TrimSpace(r.Text) {
			said += ", nor any part of it"
		}
		if said += "."; h.Why != "" {
			said, then = said+" The rule's reason: "+sentence(h.Why), otherWay
		}
	}
	return said + then + ruledOut
}

// mayBe is for a command of which it cannot be told whether it is the one that is forbidden.
// What the model can do about it is to say it plainly.
func mayBe(h execpolicy.Hit) string {
	return fmt.Sprintf(" That is because %q may be %q, which a rule forbids%s: %s. If it is something else, write it so that this can be told, and run that: each command with its words as they are, no variables, no $(…), no options between a program and its subcommand. If it is that, leave it, do what is left without it, and say so in your answer.",
		h.Text, h.Rule, because(h), h.Doubt)
}

// sentence is text with an end: what the user wrote may have none, and more comes behind it.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if last, _ := utf8.DecodeLastRuneInString(text); unicode.IsLetter(last) || unicode.IsDigit(last) {
		text += "."
	}
	return text
}

// because is the rule's reason, if it has one.
func because(h execpolicy.Hit) string {
	if why := strings.TrimSpace(h.Why); why != "" {
		return fmt.Sprintf(" (%s)", why)
	}
	return ""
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
