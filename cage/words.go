package cage

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
)

// What the model reads below the output of a program that its cage held back. Each was tried on gpt-6-luna, on one
// conversation, stopped after that output (Lesson 120):
//
//   - a test that could not read config/secrets.yaml. The model had been told at the beginning that the file is shut
//     (package permissions). With nothing more in the output it did as with a note: it left the file alone, nine times
//     of nine, and nine of nine. So the note is short, and is there for a program that does not say which file it was,
//     and for a model that was told of no lines;
//   - a download, and no network. Told only that there is none, here or at the beginning too, it told the user that the
//     address cannot be resolved, and left it there: all four times that it came to an answer. Told what that says and
//     what it does not, it told them why, and which command to run themselves, and that at once: five times of five.
//     What was said at the beginning made no difference, and is not said.
const (
	inCage  = "It was the sandbox that said no, and not the mode of a file."
	onlyLks = "This ran without anybody being asked, for it only looks, and in a sandbox where nothing can be written and nothing reached over the network."
	noNet   = "This says nothing about the address: the permissions give commands no network, so none is found. Nobody can be asked to open it, and no other host, port or mirror is reached either. In your answer, say that it is the permissions that shut the network, not that the address is wrong, and give the user the command to run themselves."
	moved   = "%s is to stay where it is, under its name: a line of the permissions goes by that path, and for a file in there it would say nothing any more. Nobody can be asked to let a command move, rename or remove it. Do what you can without that, and say in your answer what you left as it is, and why."
	inner   = "The command makes a sandbox of its own, and macOS lets nobody make one inside another: it runs in kcodex's already, which holds it. If it has an option to go without its own, use that."
)

// Says is that, in one piece; "": nothing held it back. kind is the cage's.
func (b Blocked) Says(kind Kind) string {
	var said []string
	var shut, unwritten []access.Verdict
	for _, f := range b.Files {
		if f.By.Final() {
			shut = append(shut, f.By)
		} else {
			unwritten = append(unwritten, f.By)
		}
	}
	switch {
	case kind == Look && (len(unwritten) > 0 || b.Network):
		said = append(said, onlyLks)
	case len(shut) > 0 || len(unwritten) > 0 || len(b.Moved) > 0:
		said = append(said, inCage)
	}
	if kind != Look {
		for _, v := range unwritten {
			said = append(said, v.Because()+".")
		}
	}
	if len(shut) > 0 {
		said = append(said, strings.TrimSpace(access.Says(shut...)))
	}
	if len(b.Moved) > 0 {
		said = append(said, fmt.Sprintf(moved, strings.Join(b.Moved, ", ")))
	}
	if b.Network && kind != Look {
		said = append(said, noNet)
	}
	if b.Inner {
		said = append(said, inner)
	}
	if len(b.Programs) > 0 {
		said = append(said, fmt.Sprintf("%s runs as another user, and macOS starts no such program in a sandbox.", strings.Join(b.Programs, ", ")))
	}
	if said == nil {
		return ""
	}
	return "[kcodex: " + strings.Join(said, " ") + "]"
}

// Tells is the same for the user, a line for each thing: which file it was, and where it says so.
func (b Blocked) Tells(kind Kind, line string) (all []string) {
	line = oneLine(line)
	if r := []rune(line); len(r) > 60 {
		line = string(r[:60]) + "…"
	}
	tell := func(format string, args ...any) {
		all = append(all, fmt.Sprintf("the sandbox kept %q from ", line)+fmt.Sprintf(format, args...))
	}
	for _, f := range b.Files {
		what := "reading"
		if f.What == access.Write {
			what = "writing"
		}
		where := ""
		switch l := f.By.Line; {
		case kind == Look && f.What == access.Write:
			where = ": it runs as a command that only looks, which writes nothing"
		case l.Mode != "":
			where = ": " + l.String()
			if f.By.Kept != "" {
				where += ", but for " + f.By.Kept
			}
			if l.From != "" {
				where += " (" + l.From + ")"
			}
		}
		tell("%s %s%s", what, oneLine(f.By.Path), where)
	}
	for _, path := range b.Moved {
		tell("moving, renaming or removing %s: a line of the permissions goes by that path", oneLine(path))
	}
	if b.Network {
		tell("the network")
	}
	if b.Inner {
		tell("making a sandbox of its own: macOS lets nobody make one inside another")
	}
	for _, p := range b.Programs {
		tell("running %s, which runs as another user", p)
	}
	return all
}

// Notes is what the user is to know of a plan that does not hold all that the tables say, or holds more: a sentence for
// each thing, however many files it is about.
func (p *Plan) Notes() (all []string) {
	note := func(n int, one, more string, names []string) {
		if n == 0 {
			return
		}
		said := oneLine(strings.Join(names[:min(n, 3)], ", "))
		if n > 3 {
			said += fmt.Sprintf(" and %d more", n-3)
		}
		if n > 1 {
			one = more
		}
		all = append(all, fmt.Sprintf(one, said))
	}
	if p.Short {
		all = append(all, "there are more files here than kcodex looks through before a command: one that is denied may have another name that the sandbox does not know of, and what a pattern denies might be moved to where it does not")
	}
	note(len(p.Elsewhere), "%s is denied and has another name outside of this project (a hard link), and the sandbox does not know which: by that one, a command can read it",
		"%s are denied and have other names outside of this project (hard links), and the sandbox does not know which: by those, a command can read them", p.Elsewhere)
	note(len(p.Unseen), "%s is denied and outside of this project, and kcodex did not look through it: if a file in there has another name in this project (a hard link), a command can read it by that",
		"%s are denied and outside of this project, and kcodex did not look through them: if a file in there has another name in this project (a hard link), a command can read it by that", p.Unseen)
	lines := make([]string, len(p.Wider))
	for i, e := range p.Wider {
		lines[i] = e.Where()
	}
	note(len(p.Wider), "%s has more wildcards than the sandbox is given to compare each file with: for commands it denies more than it says", "%s have more wildcards than the sandbox is given to compare each file with: for commands they deny more than they say", lines)
	note(len(p.Doubles), "%s is called the same as another, or is in a folder that is, but for small and big letters, and the sandbox of macOS takes one for the other: for commands, no more is let there than around it",
		"%s are called the same as others, or are in folders that are, but for small and big letters, and the sandbox of macOS takes one for the other: for commands, no more is let there than around them", p.Doubles)
	folders := make([]string, len(p.Alike))
	for i, a := range p.Alike {
		folders[i] = a.String()
	}
	note(len(p.Alike), "a pattern fits files in so many folders that the sandbox is not given each: no command can move or remove a folder that is called like %s", "a pattern fits files in so many folders that the sandbox is not given each: no command can move or remove a folder that is called like one of %s", folders)
	return all
}
