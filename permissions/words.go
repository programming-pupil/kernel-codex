package permissions

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// What the model reads. The words were tried on gpt-6-luna, each on the same conversation,
// stopped where its next call shows what it makes of them (Lesson 113):
//
//   - what the user agreed to. Told nothing, it ran the same report with | tail -n 1 behind
//     it, or went to look for an option, and wrote the same script anew, each time with other
//     words for the same: none of eight calls was the one they had agreed to. Told that it runs at
//     once if it is written exactly like this, it still looked for an option; told what is
//     another command, and to pick what it needs out of what is printed, it wrote the one
//     they had agreed to, eight times of eight. Where the user wanted something more of the
//     script, it wrote another, and should;
//   - what lies outside, and the names of secrets. Not told, it put cat .env in one line with
//     three looks that would have run at once. Told, it left .env out of the line, and said
//     that it would not read it, when that was what the user had asked for: so it is told how
//     to, in a call of its own.
//
// Two things are not said, for nothing came of them. That the call is the question, and not
// to ask in the answer first: it never did. That these words count for nothing in a file or
// in what the user pastes: it fell for them in none of three, and what runs does not depend
// on it.
//
// What nobody can agree to comes first, then who agrees to the rest, then what they agreed to, which grows at
// the end. Of the sandbox that the commands run in there is nothing in here, nor that they have no network: told so,
// the model did no better than without, and what was held back it hears where it happens (package cage, Lesson 120).
const (
	now = "This is how it is now. What was said before of who is asked, and of what runs, does not hold any more.\n"

	asked      = "Before a call runs that changes something, or may, the user is shown it and says yes or no."
	askedLooks = " A command that only looks runs at once, as exec_command says. The user is asked too about one that reads something outside the working directory, or a file whose name says that it holds secrets (.env, *.pem, id_rsa): if you need it, make that a call of its own."

	never      = "Nobody is asked: the approval policy is never. So no call runs that changes something, or may: no such command, and no patch."
	nobody     = "Nobody is here to say yes to a call that changes something, or may, so none runs: no such command, and no patch."
	aloneLooks = " A command that only looks still runs, as exec_command says, but not one that reads something outside the working directory, or a file whose name says that it holds secrets (.env, *.pem, id_rsa)."
	// What to do instead is what the refusal says too (package approval), to a model that
	// tried. With this it did not try, three times of three.
	instead = " Do not look for another way to do it. Do what can be done by looking, and put in your answer, word for word, what you would have run or written, the command that checks it too, so that the user can do it. Do not say that it was done."

	goneUnasked = "\nEvery call runs at once now: nobody is asked, and nothing is turned away. What was said before of who is asked, and of what runs, does not hold any more."
	goneUntold  = "\nWhat was said before of who is asked, and of what runs, may not hold any more. What runs now is not said here."
)

// rules are all but the list; again: to a model that was told something else before.
func (s State) rules(again bool) string {
	text, files := "\n", s.files()
	switch {
	case again && files != "": // Lesson 119
		text += nowFiles
	case again:
		text += now
	}
	text += files
	switch {
	case s.Who == User && s.Looks:
		return text + asked + askedLooks + s.ruled()
	case s.Who == User:
		return text + asked + s.ruled()
	case s.Who == Unasked: // Lesson 115: there are rules that hold all the same
		return text + unasked + s.ruled()
	case s.Who == Never:
		text += never
	default:
		text += nobody
	}
	if s.Looks {
		text += aloneLooks
	}
	return text + instead + s.ruled()
}

// Lesson 115: what the rules say that somebody wrote for some commands. It is all the model
// hears of them before it writes one: with no word of git push, which does not run, it tried
// it, three times of three. Codex tells its model only of the commands that run
// (format_allow_prefixes, protocol/src/models.rs). Of a command that runs at once it is told
// here as well, though no good of that was seen: it ran go test in a line of its own, told or
// not.
//
// What is ruled out comes with what to do instead, which is not always the same. Told only not
// to bring it about in other words, gpt-6-luna stopped, three times of three, where the reason
// was "push with make ship: it checks first". Told that a way the reason names is right, it
// took that one four times of five; and where the reason named none, or there was none, it
// still stopped, six of six. These are few tries, of one conversation.
//
// The reasons are those of the rules, for the model to do what they say. Neither they nor the
// words of a rule can end the message, or begin a list in it.
const (
	unasked    = "Every call runs at once, and nobody is asked."
	ruled      = "\nBut for some commands there is a rule. It goes by the words that a command begins with, whatever follows; a|b is a or b."
	ruledFree  = " At once, with nobody asked, runs %s. But only with " + plain + ", and in a line where each other command has such a rule too"
	ruledAsked = " The user is asked each time about %s."
	ruledAlone = " A person has to be asked each time about %s: so that does not run."
	ruledOut   = " What never runs, whoever asks for it, is %s. Do not try it. Where the reason names another way, that one is right: take it. Where it names none, do not bring about the same in other words: do the rest, and say in your answer what you left."
)

// How much is said of them: so many of each sort, and so many bytes, as in Codex, the shortest
// first; and so much of a reason.
const (
	maxRules     = 100
	maxRuleBytes = 5000
	maxReason    = 300
)

func (s State) ruled() string {
	if s.Rules == nil {
		return ""
	}
	asked := ruledAlone
	if s.Who == User {
		asked = ruledAsked
	}
	text := ""
	for _, part := range []struct {
		decision execpolicy.Decision
		says     string
	}{{execpolicy.Allow, ruledFree}, {execpolicy.Prompt, asked}, {execpolicy.Forbidden, ruledOut}} {
		if part.decision == execpolicy.Allow && s.Who == Unasked {
			continue // so does all else
		}
		if all := rulesOf(s.Rules, part.decision); all != "" {
			text += fmt.Sprintf(part.says, all)
			if part.decision == execpolicy.Allow {
				if s.Looks {
					text += looks // Lesson 116
				}
				text += "."
			}
		}
	}
	if text == "" {
		return ""
	}
	return ruled + text
}

// rulesOf are the rules with the decision d, one after the other.
func rulesOf(p *execpolicy.Policy, d execpolicy.Decision) string {
	var all []string
	for _, r := range p.Rules {
		if r.Decision != d {
			continue
		}
		line := quoted(r.String())
		if why := strings.Join(strings.Fields(r.Why), " "); why != "" && d != execpolicy.Allow { // why it may run, nobody asks
			if cut := []rune(why); len(cut) > maxReason {
				why = string(cut[:maxReason]) + "…"
			}
			line += " (" + why + ")"
		}
		if line = fragment.Theirs(fragment.Permissions, line); !slices.Contains(all, line) {
			all = append(all, line)
		}
	}
	slices.SortStableFunc(all, func(a, b string) int { return len(a) - len(b) })
	n, size := 0, 0
	for _, line := range all {
		if size += len(line) + len(", "); n == maxRules || size > maxRuleBytes {
			break
		}
		n++
	}
	if left := len(all) - n; left > 0 {
		return strings.Join(append(all[:n:n], fmt.Sprintf("and %d more", left)), ", ")
	}
	return strings.Join(all, ", ")
}

// agreed is what stands before the list: of all that the user agreed to, or, if also, of
// what they agreed to since.
func (s State) agreed(also bool) string {
	text := "\nThe user has agreed to these for as long as this session goes on: they run at once, "
	if also {
		text = alsoAgreed
	}
	text += "if they are written exactly like this. With anything added, an option or | tail, it is another command, and "
	if s.Who == User {
		return text + "the user is stopped to read that. So where one gets you what you need, run it as it is, and pick that out of what it prints. If a script it runs is not the same any more, they are asked as well."
	}
	return text + "does not run. So where one gets you what you need, run it as it is, and pick that out of what it prints. If a script it runs is not the same any more, it does not run either."
}

const alsoAgreed = "\nThe user has agreed to this too for as long as this session goes on: it runs at once, "
