package permissions

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 116: the model hears what the user said yes to from now on, so that it writes a line that
// has nothing else in it to ask about. What they say so of while it works is said alone, and not
// with all there was: Codex once had the whole list go out again after each, and does not any more
// (core/src/context/world_state/permissions.rs).
//
// They are not with the rules (ruled), which are the same as long as the session is open: one
// more there, and all of this would be told anew.

// What may stand in a line with one is said to the letter, for that is where it goes wrong. Told
// only that the line may have what looks, gpt-6-luna ran ./check.sh with | rg behind it twice of
// three times, and with | awk once, which is asked about; told nothing at all, with awk three times
// of three. Told which programs do, it took rg or grep nine times of nine. (What is said of more
// words and options was put more exactly after that, and not tried again.)
const (
	keptHead = "The user has said yes, from now on, to every command that begins with "
	keptOf   = "one of these: "
	keptToo  = "one of these too: "
	keptHow  = "it runs at once, with nobody asked. That is so for files below the working directory, with " + plain + ", and if all else in the line is such a command too, %s. With one more word that says what to do, make test deploy for make test, or with an option that is not known to be harmless, go test -exec for go test, it is another command. So is a script with an option or a word that the user has not seen with it."

	plain = "plain words (no variable, no $(…), no > to a file)"
	// looks is the rest of a list of what may stand in the line. Behind a command that changes
	// something no file is looked at without asking: tools.Turn.allowed.
	looks = ", or only looks at what comes through the pipe, as rg, grep, tail and wc do, and awk does not. What looks at a file after it, head or git diff, is not in that: make it a call of its own, and it runs at once too"
)

// begin is the list of them; also: of those said so of since.
func (s State) begin(lines []string, also bool) string {
	text, or := keptHead+keptOf, "or has a rule that lets it run"
	if also {
		text = keptHead + keptToo
	}
	if s.Looks {
		or = "has a rule that lets it run" + looks
	}
	return text + fmt.Sprintf(keptHow, or) + "\n" + list(lines, len(lines), maxRuleBytes)
}

// kept are the words of each, as the model would write them, oldest first.
func (s State) kept() (lines []string) {
	if s.Kept == nil || s.Who == Unasked { // all of it runs
		return nil
	}
	for _, r := range s.Kept.Rules {
		if r.Decision != execpolicy.Allow {
			continue
		}
		if line := fragment.Theirs(fragment.Permissions, quoted(r.String())); len(line) <= maxReason && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return lines
}

// newest are as many of lines as are told: what is left out runs all the same.
func newest(lines []string) []string {
	size := 0
	for i, line := range slices.Backward(lines) {
		if size += len(mark) + len(line) + 1; len(lines)-i > maxRules || size > maxRuleBytes {
			return slices.Clone(lines[i+1:])
		}
	}
	return slices.Clone(lines)
}

// cutKept is body without that list, which is the last thing in it, and the lines of it.
func cutKept(body string) (before string, lines []string) {
	i := strings.Index(body, "\n"+keptHead)
	if i < 0 {
		return body, nil
	}
	before, rest := body[:i+1], body[i+1:]
	_, rest, _ = strings.Cut(rest, "\n"+mark)
	return before, strings.Split(strings.TrimSuffix(rest, "\n"), "\n"+mark)
}
