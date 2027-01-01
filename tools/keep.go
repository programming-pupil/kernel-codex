package tools

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Lesson 116: yes, from now on. The user is asked about one command, and says yes to all that
// begin as it does; where it ends, what it begins with, package remember says. All that is so
// agreed to has to be there for them to read first, so much of this is about when that yes is
// not to be had.

// keptRule is the rule the user said yes to from now on, that lets c run in each of dirs: where
// the line runs, and where the cd in front of c leads. It is one that they would be shown for c,
// too (Table.Allowed). They said so of this project: what names a file somewhere else they are
// asked about, whatever it begins with. touch is one thing in here, and another in their home. A
// rule has no way to say that, so it is said here.
func (t Turn) keptRule(c shellsplit.Command, dirs ...string) (h execpolicy.Hit, ok bool) {
	h, ok = t.Keeps.Allowed(t.kept(), c.Args, c.Text)
	for _, dir := range dirs {
		ok = ok && t.strays(c.Args, dir) == "" && len(t.ownIn(c.Text, dir)) == 0
	}
	return h, ok
}

func (t Turn) kept() *execpolicy.Policy {
	if t.Kept == nil {
		return nil
	}
	return t.Kept()
}

// strays says which of args is the first that names a file not below where the session works, or
// one of git's own, which are no files of the project's: a hook there is a program, and the next
// git commit runs it. "": none does. It goes by how it is written: where a link leads is not
// looked at, nor is what a program makes of a word that looks like none.
func (t Turn) strays(args []string, dir string) string {
	away := func(path string) bool {
		return strings.HasPrefix(path, "~") || (filepath.IsAbs(path) || strings.Contains(path, "..")) && t.away(within(dir, path))
	}
	gits := func(path string) bool { return path != "" && hasDir(t.fromCwd(within(dir, path)), ".git") }
	if gits(".") {
		return "it runs in .git, and what is there git goes by"
	}
	for _, a := range args {
		_, value, _ := strings.Cut(a, "=") // --file=/etc/x
		behind := ""
		if len(a) > 2 && a[0] == '-' { // -C/etc
			behind = a[2:]
		}
		for _, path := range []string{a, value, behind} {
			switch {
			case away(path):
				return a + " is outside of where you work"
			case gits(path):
				return a + " is in .git, and what is there git goes by"
			}
		}
	}
	return ""
}

// fromCwd is path as seen from where the session works, if it is below that: what the project
// lies in says nothing.
func (t Turn) fromCwd(path string) string {
	if rel, ok := below(absolute(t.Cwd), path); ok {
		return rel
	}
	return path
}

// hasDir says whether name is one of the folders in path, or the file. On a Mac .GIT is the
// same as .git.
func hasDir(path, name string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), func(s string) bool { return strings.EqualFold(s, name) })
}

// led is where the line goes on behind c, one that only looks and runs in dir: if it is a cd, it
// is the first of the line, and has one word, or readonly would not say so.
func led(c shellsplit.Command, dir string) string {
	if c.Args[0] == "cd" {
		return within(dir, c.Args[1])
	}
	return dir
}

// mostKept is how many rules one yes may keep. Each is a line to read.
const mostKept = 5

// notTheirShell is how the reason ends why a command for another shell than the user's is none to say
// yes to from now on.
const notTheirShell = ", and not for your shell"

// keep is what a yes from now on to r, a command that is asked about, would keep; or why there is
// none. "" and nothing: there is no place to keep it, or a rule has it asked about each time, and
// r says so already. parts is what readonly says of its commands; nil: nothing.
func (t Turn) keep(r approval.Request, parts []readonly.Part) (keep []remember.Offer, why string) {
	if t.Keeps == nil || r.Once {
		return nil, ""
	}
	if r.Shell != t.Shell.User.Path {
		return nil, "it is for " + filepath.Base(r.Shell) + notTheirShell
	}
	if t.away(r.Dir) {
		return nil, "it runs outside of where you work"
	}
	l := shellsplit.Split(r.Text)
	if l.Rest != nil {
		return nil, "not all of it is understood: " + l.Rest.Why
	}
	var cuts []remember.Cut
	all := &execpolicy.Policy{}
	if k := t.kept(); k != nil {
		all.Add(k)
	}
	with := t
	with.Kept = func() *execpolicy.Policy { return all }
	at := r.Dir
	for i, c := range l.Commands {
		if len(parts) == len(l.Commands) && parts[i].Why == "" { // it only looks
			at = led(c, at)
			continue
		}
		if t.Rules.Allow(c.Args) != nil {
			continue
		}
		if _, ok := with.keptRule(c, r.Dir, at); ok { // or one before it in the line is the same
			continue
		}
		cut, why := t.Keeps.Cut(c.Args)
		if why != "" {
			return nil, why
		}
		for _, dir := range []string{r.Dir, at} {
			if why := t.strays(c.Args, dir); why != "" {
				return nil, why
			}
		}
		all.Rules = append(all.Rules, remember.Rule(cut.Words))
		cuts = append(cuts, cut)
	}
	if len(cuts) > mostKept {
		return nil, fmt.Sprintf("it would be %d rules at once", len(cuts))
	}
	if hits, left := with.allowed(r.Text, r.Dir, parts); hits == nil {
		for _, p := range left {
			if p.Why != "" {
				return nil, p.Text + " would be asked about all the same: " + p.Why
			}
		}
		return nil, "it would be asked about all the same"
	}
	for _, c := range cuts {
		o := remember.Offer{Words: c.Words, Project: c.Project}
		if line := remember.Line(c.More); line != strings.TrimSpace(r.Text) && with.runs(line, r.Dir) { // what they read already tells them nothing
			o.As = line
		}
		if line := remember.Line(c.Other); len(c.Other) > 0 && !with.runs(line, r.Dir) {
			o.Not = line
		}
		keep = append(keep, o)
	}
	return keep, ""
}

// runs says whether line would run in dir by a rule, and nobody be asked.
func (t Turn) runs(line, dir string) bool {
	hits, _ := t.allowed(line, dir, nil)
	return hits != nil && len(t.Rules.Stops(line)) == 0
}
