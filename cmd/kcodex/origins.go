package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 114: whoever is asked about a command sees which of its words they never said, and
// where the model had read them.

// How much is said of those, unless all of it is wanted.
const originsShown, originChars = 3, 80

// origins says it of r's. more is how many it leaves out, unless whole. It comes before why
// kcodex asks, and far from what the model says: that one was written by who may have been
// fooled.
//
// Where there is nothing to say, it says nothing: that is no sign that all is well
// (approval.Origin).
func (p *execPrinter) origins(r approval.Request, whole bool) (more int) {
	for i, o := range r.Origins {
		if i == originsShown && !whole {
			left := len(r.Origins) - i
			fmt.Fprintln(p.w, p.style(fmt.Sprintf("… and %d more", left), yellow))
			return more + left
		}
		what := "you never said " + clip(inLine(o.Text), originChars)
		switch {
		case o.Site:
			what = "you never named the site " + clip(inLine(o.Text), originChars)
		case o.Text == r.Text:
			what = "you never said this"
		}
		fmt.Fprintln(p.w, p.style(what+": it is in "+whereFrom(o), yellow))
	}
	return more
}

// whereFrom is what the model had read o in.
func whereFrom(o approval.Origin) string {
	switch o.From {
	case approval.FromRules:
		return "the " + agentsmd.Name + " of this project"
	case approval.FromSummary:
		return "the summary of what came before, and who said it first is lost"
	}
	if o.File != "" {
		return "the file " + clip(inLine(o.File), originChars)
	}
	call := clip(inLine(o.Call), originChars)
	switch {
	case o.Tool == tools.WebNamespace+"."+tools.WebRunName:
		return "what the web search found"
	case o.Tool == "write_stdin":
		return "what a program that runs printed"
	case o.Call == "" && o.Tool == "":
		return "what the model was given to read"
	case o.Call == "":
		return "what " + inLine(o.Tool) + " returned"
	case o.Tool == "" || o.Tool == "exec_command": // "": the user ran it
		return "what this printed: " + call
	case o.Tool == "exec":
		return "what this script gave back: " + call
	case o.Tool == "list_dir":
		return "the names of the files in " + call
	}
	return "the file " + call
}

// projectRules says for the header whose rules the model is told besides the user's: those
// of the project cwd is in, and whether the user ever said that they trust it. Anybody who
// has you clone their repository gets to write them, and kcodex tells them as rules, as
// Codex does, until the user says not to. It does not ask: most of the work is in projects
// of one's own. It says so, and how to have it otherwise. "": there are none.
func projectRules(c *agentsmd.Config, cwd string) string {
	if c == nil {
		return ""
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	rules, _ := agentsmd.NewReader(*c).Read(cwd) // what is wrong with them, the session says
	var files []string
	for _, f := range rules.Sources {
		if f.User || f.Host {
			continue
		}
		path := f.Path
		if rel, err := filepath.Rel(cwd, path); err == nil {
			path = rel
		}
		files = append(files, inLine(path))
	}
	if len(files) == 0 {
		return ""
	}
	s := strings.Join(files, ", ")
	if c.Trusted != nil && !c.Trusted(cwd) {
		s += " (you never said whether you trust this project: -trust says so, -c project_doc_max_bytes=0 leaves them out)"
	}
	return s
}
