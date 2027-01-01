// Package permissions tells the model what runs at once, what a person is asked about
// first, and what they have agreed to already. Lesson 113.
//
// None of it decides anything. What may run, the session decides, by what it knows
// itself (session/approval.go): the policy, whether anybody is there, what the user
// agreed to. This package is given the same, and puts it into words. So the model can
// write a command that the user need not be asked about, and does not try what cannot
// run; if it does all the same, or takes somebody else's words for these, the session
// is where it was.
//
// Up to Lesson 112 the model had it from the description of exec_command, and of what
// the user agreed to it heard nothing. The tools are the first thing in a request: with
// another policy they were others, and the server read the whole conversation anew. So
// what holds in every session with somebody to ask, or nobody, is said there (which
// lines only look), and what may change while it goes on is said here, in a message at
// the end, once it has.
//
// Codex has it in prompts/src/permissions_instructions.rs and core/src/context/
// world_state/permissions.rs. It keeps what it told the model beside the history; here
// it is read back from it (package worldstate).
package permissions

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Who is who agrees to what has to be agreed to.
type Who int

const (
	// Untold: the model is to be told nothing (include_permissions_instructions = false).
	Untold Who = iota
	// Unasked: nobody, for nothing has to be: every call runs (-yolo).
	Unasked
	// User: whoever sits there, each time.
	User
	// Never: nobody, for the approval policy is never to ask.
	Never
	// Nobody: nobody is there.
	Nobody
)

// State is how it is now.
type State struct {
	Who Who
	// Looks: a command that only looks runs at once (Lesson 111), as exec_command says.
	Looks bool
	// Agreed is what the user agreed to for as long as the session goes on, oldest first.
	// It runs whatever Who is.
	Agreed []approval.Request
	// Files are what may be read and changed. Lesson 119.
	Files Files
	// Rules are the user's for commands, and those of whoever else has a say. They are the
	// same as long as the session is open. Lesson 115.
	Rules *execpolicy.Policy
	// Kept are those the user said yes to from now on, oldest first: in this project, before the
	// session or while it goes on. They let run what begins so whatever Who is. Lesson 116.
	Kept *execpolicy.Policy
	// Shell and Login are how a command is started that does not say.
	Shell string
	Login bool
}

// What a list of what was agreed to has at most: the newest of it, so many lines and so
// many bytes, for all of it is said again once one is gone. A line longer than maxOne is
// not in it. What is left out runs all the same, and the model has it further up, where it
// wrote it. Codex's list has 100, and 5,000 bytes, the shortest first.
const (
	maxLines = 20
	maxBytes = 4000
	maxOne   = 2000
)

// Section is s as the session tells it: after the instructions, if those are others now,
// for of two developer messages that disagree the model goes by the later (Lesson 84), and
// new instructions may say to run the tests where none can run.
func (s State) Section() worldstate.Section {
	if s.Who == Untold || s.Who == Unasked && !s.held() {
		return section{s}
	}
	return worldstate.After(fragment.ModelInstructions, section{s}, s.whole(true))
}

// held says whether rules stop some calls though every other one runs, and nobody is asked; or some files are
// not to be had (Lesson 119).
func (s State) held() bool {
	return s.Who == Unasked && (s.Rules.Has(execpolicy.Prompt, execpolicy.Forbidden) || s.Files.Tell)
}

type section struct{ State }

func (section) Kind() fragment.Kind { return fragment.Permissions }

// Say is what to tell a model that was told told: all of it, if it was told nothing or
// something else; or only what the user has agreed to since. The first is for what is
// gone too: what the user does not agree to any more, as the session was opened again,
// cannot be taken out of a list but by another list.
func (s section) Say(told []string) string {
	last, listed, begun := s.standing(told)
	switch {
	case s.Who == Untold && (last == "" || last == goneUntold), s.Who == Unasked && !s.held() && (last == "" || last == goneUnasked):
		return ""
	case s.Who == Untold:
		return goneUntold + "\n"
	case s.Who == Unasked && !s.held():
		return goneUnasked + "\n"
	case last == "":
		return s.whole(false)
	case last != s.rules(false) && last != s.rules(true):
		return s.whole(true)
	}
	all, kept := s.lines(), s.kept()
	gone := func(listed, all []string) bool {
		return slices.ContainsFunc(listed, func(line string) bool { return !slices.Contains(all, line) })
	}
	if gone(listed, all) || gone(begun, kept) {
		return s.whole(true)
	}
	// What is older than the last one it knows was left out: there were too many.
	newer := all
	for i, line := range slices.Backward(all) {
		if slices.Contains(listed, line) {
			newer = all[i+1:]
			break
		}
	}
	text := ""
	if len(newer) > 0 {
		text = s.agreed(true) + "\n" + list(newer, maxLines, maxBytes)
	}
	if kept = slices.DeleteFunc(newest(kept), func(line string) bool { return slices.Contains(begun, line) }); len(kept) > 0 {
		text = cmp.Or(text, "\n") + s.begin(kept, true)
	}
	return text
}

// standing is what a model goes by that was told told: the rules of the last message that
// has any, and the lines of its list and of those that came after it, and begun, of its other
// list. rules is "" if it was told nothing.
func (s State) standing(told []string) (rules string, listed, begun []string) {
	for _, body := range slices.Backward(told) {
		body, kept := cutKept(body)
		begun = append(kept, begun...)
		if body == "\n" {
			continue
		}
		before, lines := cut(body)
		listed = append(lines, listed...)
		if !strings.HasPrefix(before, alsoAgreed) {
			return strings.TrimSuffix(before, s.agreed(false)), listed, begun
		}
	}
	return "", listed, begun
}

// cut is body without its list, and the lines of that.
func cut(body string) (before string, lines []string) {
	before, rest, ok := strings.Cut(body, "\n"+mark)
	if !ok {
		return strings.TrimSuffix(body, "\n"), nil
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(rest, "\n"), "\n"+mark) {
		lines = append(lines, line)
	}
	return before, lines
}

// mark is in front of each line of the list, and of no other line.
const mark = "- "

// list is lines as they are told, the newest if there are more than most, or than size bytes.
func list(lines []string, most, size int) string {
	var text string
	for i, line := range slices.Backward(lines) {
		if len(lines)-i > most || len(text)+len(line) > size {
			break
		}
		text = mark + line + "\n" + text
	}
	return text
}

// whole is all of it; again: to a model that was told something else before.
func (s State) whole(again bool) string {
	text := s.rules(again)
	if all := s.lines(); len(all) > 0 {
		text += s.agreed(false) + "\n" + list(all, maxLines, maxBytes)
	} else {
		text += "\n"
	}
	if all := newest(s.kept()); len(all) > 0 {
		text += s.begin(all, false)
	}
	return text
}

// lines are what the user agreed to, a line for each: what the model has to write. A
// command is written as it is in the arguments of a call, in JSON, so that one of several
// lines is one line here, and what is to be written is what is read. The words are the
// model's own, or whoever's it had them from, and this is a developer message: no mark in
// them ends it.
func (s State) lines() (lines []string) {
	add := func(line string) {
		if line = fragment.Theirs(fragment.Permissions, line); len(line) <= maxOne && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	if s.Who == Unasked {
		return nil // all of it runs
	}
	for _, r := range s.Agreed {
		switch {
		case r.Kind == approval.Patch:
			for _, p := range r.Paths {
				add("changes to the file " + quoted(p))
			}
		case r.Kind == approval.Command:
			line := quoted(strings.TrimSpace(r.Text)) + " in " + quoted(r.Dir)
			for _, arg := range []struct {
				is, usual bool
				says      string
			}{
				{r.TTY, false, `"tty": true`},
				{r.Shell != s.Shell, false, `"shell": ` + quoted(r.Shell)},
				{r.Login != s.Login, false, fmt.Sprintf(`"login": %t`, r.Login)},
			} {
				if arg.is != arg.usual {
					line += ", with " + arg.says
				}
			}
			add(line)
		case r.Same != "":
			add("any call of " + r.Tool)
		default:
			add(r.Tool + " with " + quoted(strings.TrimSpace(r.Text)))
		}
	}
	return lines
}

// quoted is s as a string in JSON, as a model writes it: no \u003c for a <.
func quoted(s string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s) // a string: it cannot fail
	return strings.TrimSuffix(b.String(), "\n")
}
