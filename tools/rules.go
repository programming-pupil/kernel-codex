package tools

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Lesson 115: the user's rules for commands, package execpolicy, come before all else that
// says whether somebody is asked. In this order:
//
//  1. A command of the line is forbidden for sure: it does not run, and nobody is asked.
//  2. One is to be asked about, or may be one that is forbidden: the user is asked, each
//     time, though it is one that only looks.
//  3. Each is one that a rule allows, or only looks: it runs.
//  4. No rule is about it: as if there were none (Lessons 110 and 111).
//
// The first two go by what may be in the line, the third by what is.

// forbidden is a Request for what the rules of stops forbid for sure.
func forbidden(stops []execpolicy.Hit) (approval.Request, bool) {
	sure := slices.DeleteFunc(slices.Clone(stops), func(h execpolicy.Hit) bool { return h.Decision != execpolicy.Forbidden || h.Doubt != "" })
	return approval.Request{Need: approval.Forbidden, Rules: sure}, len(sure) > 0
}

// allowed are the rules because of which line runs in dir without anybody being asked; nil: it
// does not. Who wrote that "make test" may run meant the command here, and not the one of
// another project: so it has to run where the session works.
//
// A command that only looks needs no rule, if another one in the line has one: parts is what
// readonly says of them. But it said so before the line ran. Once a command has that a rule
// allows, nothing is where it was: after git pull, notes.md may be a link to a key. So
// behind one, a command may look at what comes in, as tail -n 1 does, and at no file.
//
// Nor does a rule that allows cd say where the rest may run. The cd of cd web && make test is
// one that only looks: readonly knows where that goes. Behind any other nobody knows where the
// line is.
//
// The environment of the line stays as it is, though a git status alone in it would get
// another (gitrepo.Calm): that would have git commit, which a rule allows, skip the user's
// hooks without a word.
func (t Turn) allowed(line, dir string, parts []readonly.Part) []execpolicy.Hit {
	l := shellsplit.Split(line)
	if !t.Rules.Has(execpolicy.Allow) || l.Rest != nil || t.away(dir) {
		return nil
	}
	var hits []execpolicy.Hit
	for i, c := range l.Commands {
		looks := len(parts) == len(l.Commands) && parts[i].Why == ""
		if !looks && slices.Contains(moves, c.Args[0]) && i+1 < len(l.Commands) {
			return nil
		}
		if looks && (hits == nil || t.Looks.Given(c.Args)) {
			if c.Args[0] == "cd" && t.away(within(dir, c.Args[1])) { // it is the first, and has one word: readonly says so
				return nil
			}
			continue
		}
		h, ok := t.Rules.Allowed(c.Args, c.Text)
		if !ok {
			return nil
		}
		hits = append(hits, h)
	}
	return hits
}

// moves are the shell's own commands that go to another directory.
var moves = []string{"cd", "chdir", "pushd", "popd"}

// away says whether dir is none of the directories the session works in.
func (t Turn) away(dir string) bool {
	return len((approval.Request{Dir: dir, Home: absolute(t.Cwd)}).Outside()) > 0
}

// opensShell says whether what is typed at the program that command started may be read by a
// shell.
func opensShell(command string) bool {
	return slices.ContainsFunc(shellsplit.Hunt(command), func(f shellsplit.Found) bool { return !f.Words[0].Known() || shellsplit.IsShell(f.Words[0].Name()) })
}
