package agentsmd

import (
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Read reads the rules in force in dir. warnings are what the user should
// know: a file cut off, or one that cannot be read.
func (c Config) Read(dir string) (r Rules, warnings []string) {
	user, err := c.readUser()
	if err != nil {
		warnings = append(warnings, unread(err))
	}
	var project []file
	if !c.NoProject && (c.Untrusted == nil || !c.Untrusted(dir)) {
		var more []string
		project, more = c.readProject(dir)
		warnings = append(warnings, more...)
	}
	return join(dir, user, project), warnings
}

// Tell is the message that tells the model of r, after items, which it was
// sent before. false: it was told, or there is nothing to tell.
func (r Rules) Tell(items []codexapi.Item) (codexapi.Item, bool) {
	for range fragment.Said(items, fragment.AgentsMD) {
		return codexapi.Item{}, false
	}
	if r.Text == "" {
		return codexapi.Item{}, false
	}
	return fragment.New(fragment.AgentsMD, r.body(r.Text)), true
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
