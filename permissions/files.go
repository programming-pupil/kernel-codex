package permissions

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 119: the model is told which files it may read and change, before who agrees to the rest: that is what
// nobody can agree to. It is told the lines, as they stand in the table, and how they count, and not what
// kcodex makes of them. What is shut has parts that are not, and said in sentences that is soon longer than
// the table, and not as exact.
//
// Codex says what the mode is called, which folders may be written in and which files are not to be read, in the
// message this one is, and then the whole table again in the one about the environment (prompts/src/
// permissions_instructions.rs, core/src/context/environment_context.rs). Here it is said once.

// Files are what may be read and changed, in the tables that each say so by themselves.
type Files struct {
	// Tables: the profile's first. None: every file may be read and changed.
	Tables []Table
	// Tell: it is to be told. Not if it is what holds where nobody has said anything of files; but if the
	// model was told something else before, that too.
	Tell bool
}

// Table is one of them.
type Table struct {
	// Limit: it takes something away from what the profile lets. Partial: of what it does not name, it says
	// nothing (access.Profile.Partial).
	Limit, Partial bool
	Lines          []Line
}

// Line says what may be done with Path, and with all that is below it; or, if Pattern is not "", with what
// fits that below Path.
type Line struct {
	Path, Pattern string
	Mode          access.Mode
}

// OfFiles says whether body, which the model was told, has something of files.
func OfFiles(body string) bool {
	return strings.Contains(body, filesLines) || strings.Contains(body, filesAll)
}

// How much is said of the lines: so many of each table, and so many bytes of each line.
const maxFileLines, maxFileLine = 60, 400

const (
	nowFiles = "This is how it is now. What was said before of files, of who is asked, and of what runs, does not hold any more.\n"

	filesAll   = "Every file may be read and changed."
	filesLines = "Which files you may read and change goes by these lines. Each is about all that is below its path too. Of those about one file the one nearest to it counts, but what a pattern shuts is shut."
	filesRest  = " What no line is about is shut."
	filesLess  = "These take something away from that, and count by themselves:"
	filesOnly  = "And only what these let as well. What they do not name is shut:"
	// filesRead is for where somebody is there to ask. Told "read only" and no more, gpt-6-luna does not change a typo it
	// was asked to change, though the user would be asked and could say yes; told that they are asked, it asks them
	// itself, and then kcodex asks again. Without "read it as you like" it once asked whether it may read.
	filesRead = "Read only: read it as you like. A change there goes by the same calls as anywhere. Make the call, do not ask first: kcodex shows it to the user before it runs, and they say yes or no."
	filesShut = "What is shut stays shut, whoever is asked: do not try it, nor another way to the same file. Do the rest, and say in your answer what you did not see or change."
)

// files is what is said of them, with a line's end behind it; "": nothing.
func (s State) files() string {
	if !s.Files.Tell {
		return ""
	}
	text, shut, read := "", false, false
	for i, t := range s.tables() {
		root := t.all()
		for _, l := range t.Lines {
			shut, read = shut || l.Mode == access.Deny, read || l.Mode == access.Read
		}
		switch {
		case !t.Limit:
			text += filesLines
			if !root {
				text += filesRest
			}
		case i == 0: // the profile itself holds nothing back
			text += filesAll + " But " + strings.ToLower(filesLines[:1]) + filesLines[1:] + "\n" + filesLess
		case t.Partial:
			text += filesLess
		default:
			text += filesOnly
		}
		shut = shut || !root && !t.Partial
		text += "\n" + lines(t.Lines)
	}
	if text == "" {
		return filesAll + "\n"
	}
	if read && s.Who == User {
		text += filesRead + "\n"
	}
	if shut {
		text += filesShut + "\n"
	}
	return text
}

// tables are those that hold. Where everything has been agreed to beforehand, what may only be read may be
// changed, and a table that shuts nothing says nothing.
func (s State) tables() (all []Table) {
	if s.Who != Unasked {
		return s.Files.Tables
	}
	for _, t := range s.Files.Tables {
		if (t.Partial || t.all()) && !slices.ContainsFunc(t.Lines, func(l Line) bool { return l.Mode == access.Deny }) {
			continue
		}
		t.Lines = slices.Clone(t.Lines)
		for i := range t.Lines {
			if t.Lines[i].Mode == access.Read {
				t.Lines[i].Mode = access.Write
			}
		}
		all = append(all, t)
	}
	return all
}

// all says whether a line of t is about the whole disk.
func (t Table) all() bool {
	return slices.ContainsFunc(t.Lines, func(l Line) bool { return l.Path == "/" && l.Pattern == "" })
}

// lines are a line for each, and how many are left out. They do not look like those of a list of what
// was agreed to (mark).
func lines(all []Line) (text string) {
	left := 0
	for i, l := range all {
		line := fragment.Theirs(fragment.Permissions, "  "+l.String()+"\n")
		if i >= maxFileLines || len(line) > maxFileLine {
			left++
			continue
		}
		text += line
	}
	if left > 0 {
		text += fmt.Sprintf("  and %d more, which you hear of if you come to them\n", left)
	}
	return text
}

func (l Line) String() string {
	what := map[access.Mode]string{access.Write: "read and change", access.Read: "read only", access.Deny: "shut"}[l.Mode]
	at := quoted(l.Path)
	switch l.Path {
	case "/":
		at = "everything"
	case ".":
		at = "the working directory"
	}
	switch {
	case l.Pattern != "" && l.Path == "/":
		at = quoted(l.Pattern) + " anywhere"
	case l.Pattern != "":
		at = quoted(l.Pattern) + " below " + at
	}
	return at + ": " + what
}
