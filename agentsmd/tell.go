package agentsmd

import (
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// What is said of the rules told before. Codex's words.
//
// What the model has read cannot be unread: a change is told at the end, as
// every change is (Lesson 77), and has to say what becomes of the rules
// before. A session moved from a project whose commit messages end in "Refs:"
// to one whose rules say nothing of commit messages, and was asked for one.
// Told the new rules and no more, gpt-6-luna wrote three, all with "Refs:";
// with this line in front of them, three, none with it (and three times it
// wanted to see the changes first). Where it had written such a message itself
// before the move, the line made no difference: none of three without it, one
// of three with. The new project having no rules at all, the four it wrote all
// had "Refs:" when that was not said, and none of six when it was.
const (
	replaces = "These AGENTS.md instructions replace all previously provided AGENTS.md instructions.\n\n"
	gone     = "The previously provided AGENTS.md instructions no longer apply."
)

// Tell is the message that tells the model of r, after items, which it was
// sent before. false: it knows.
func (r Rules) Tell(items []codexapi.Item) (codexapi.Item, bool) { return worldstate.One(items, r) }

// Kind is the rules' name (worldstate.Section).
func (Rules) Kind() fragment.Kind { return fragment.AgentsMD }

// Say is what to tell of r a model that was told told before: all of r, if it
// was told none or is told of others than it last was; or that there are none
// any more. "": it knows.
//
// All of r, and not what changed, as the environment does: that has five
// things with a name each, and these are somebody's prose.
func (r Rules) Say(told []string) string {
	w := fragment.Words{Gone: Rules{}.body(gone)}
	if r.Text != "" {
		w.First, w.Next = r.body(r.Text), r.body(replaces+r.Text)
	}
	return w.Say(told)
}

// body is what is said between the marks: which directory the rules are for,
// and text. Codex's.
func (r Rules) body(text string) string {
	where := ""
	if r.Dir != "" {
		where = " for " + oneLine(r.Dir)
	}
	return where + "\n\n<INSTRUCTIONS>\n" + text + "\n"
}

// oneLine keeps a directory's name on the line of the heading: it may hold
// any character but a slash.
func oneLine(dir string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}
		return r
	}, dir)
}

// HasProject says whether text, a message that told the model of the rules, has a project's
// in it: the heading has the directory they are for then. Lesson 114.
func HasProject(text string) bool {
	return strings.HasPrefix(text, fragment.Of(fragment.AgentsMD).Open+" for ")
}
