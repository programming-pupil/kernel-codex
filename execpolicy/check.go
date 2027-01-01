package execpolicy

import (
	"path"
	"path/filepath"
	"slices"
)

// Match is a rule that is about a command, as codex execpolicy check prints it.
type Match struct {
	Prefix   []string `json:"matchedPrefix"` // the words of the command that the rule is about
	Decision Decision `json:"decision"`
	// Program is where the program lies, if the rule has only its name.
	Program string `json:"resolvedProgram,omitempty"`
	Why     string `json:"justification,omitempty"`
}

// Check is for whoever writes rules, to see what they say of a command of which every word is
// known: args. It goes word by word, as Codex's does, so that both say the same. What becomes
// of a line that a model writes, with all that may be in it, Allow and Stops say.
//
// resolve: /usr/bin/git is git, if no host_executable says that git lies elsewhere.
func (p *Policy) Check(args []string, resolve bool) (found []Match, strictest Decision) {
	if p == nil || len(args) == 0 {
		return nil, ""
	}
	match := func(args []string, program string) {
		for _, r := range p.Rules {
			if r.begins(args, false) {
				found = append(found, Match{args[:len(r.Pattern)], r.Decision, program, r.Why})
				strictest = Strictest(strictest, r.Decision)
			}
		}
	}
	match(args, "")
	if program := args[0]; len(found) == 0 && resolve && filepath.IsAbs(program) {
		name := path.Base(program)
		if paths, said := p.Paths[name]; !said || slices.Contains(paths, program) {
			match(append([]string{name}, args[1:]...), program)
		}
	}
	return found, strictest
}

// Covers says whether r is about each command that o is about: make about make test, and git
// push|pull about git push. Both are taken as they let commands run (Allow). Lesson 117.
func (r *Rule) Covers(o *Rule) bool {
	if len(r.Pattern) > len(o.Pattern) || o.AnyCase && !r.AnyCase {
		return false
	}
	for i, words := range r.Pattern {
		if slices.ContainsFunc(o.Pattern[i], func(w string) bool { return !r.among(words, w) }) {
			return false
		}
	}
	return true
}

// Commands are the shortest commands that r is about, one for each choice it has: git push and
// git pull for git push|pull. false: there are more than most.
func (r *Rule) Commands(most int) ([][]string, bool) {
	all := [][]string{nil}
	for _, words := range r.Pattern {
		var longer [][]string
		for _, args := range all {
			for _, w := range words {
				longer = append(longer, append(slices.Clone(args), w))
			}
		}
		if all = longer; len(all) > most {
			return nil, false
		}
	}
	return all, true
}
