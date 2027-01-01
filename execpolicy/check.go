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
