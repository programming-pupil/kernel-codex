package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/execpolicy"
)

// Lesson 115: the rules for commands, as the user gets to see them.

// commandRules reads the rules of all who may write some. What they say that kcodex does not
// go by is said on stderr.
func commandRules(stack *config.Stack, stderr io.Writer) (config.CommandRules, error) {
	said, err := stack.CommandRules()
	if err != nil {
		return said, err
	}
	for _, note := range said.Policy.Ignored {
		fmt.Fprintln(stderr, "kcodex: warning:", note)
	}
	return said, nil
}

// rulesHeader says for the header where the rules for commands are from, and how many there
// are: one that somebody else wrote may allow what the user would not. "": there are none.
func rulesHeader(said config.CommandRules, cwd string) string {
	var all []string
	for _, f := range said.From {
		where := shortPath(f.Path, cwd)
		switch {
		case f.Disabled != "":
			where += " left out (the project is not trusted)" // what to do about it, a warning says
		case f.Rules == 1:
			where = "1 in " + where
		default:
			where = fmt.Sprintf("%d in %s", f.Rules, where)
		}
		if f.Saved { // Lesson 116
			where += " (you said yes from now on)"
		}
		all = append(all, where)
	}
	return strings.Join(all, ", ")
}

// shortPath is path as somebody in cwd would write it.
func shortPath(path, cwd string) string {
	if cwd, err := filepath.Abs(cwd); err == nil {
		if rel, err := filepath.Rel(cwd, path); err == nil && filepath.IsLocal(rel) {
			return inLine(rel)
		}
	}
	home, err := os.UserHomeDir()
	if real, err := filepath.EvalSymlinks(home); err == nil { // so is path, if it is the user's
		home = real
	}
	if rel, no := filepath.Rel(home, path); err == nil && no == nil && filepath.IsLocal(rel) {
		return inLine(filepath.Join("~", rel))
	}
	return inLine(path)
}

// rulesSay says which rules a question, or a refusal, is because of, and where they stand: whoever
// wrote one, or has to live with it, can look there. What is theirs in it is on one line, and
// not longer than whyChars, unless whole. more is how many it leaves out.
func (p *execPrinter) rulesSay(r approval.Request, whole bool) (more int) {
	for i, h := range r.Rules {
		if i == rulesShown && !whole {
			left := len(r.Rules) - i
			fmt.Fprintln(p.w, p.style(fmt.Sprintf("… and %s more", plural(left, "rule")), yellow))
			return more + left
		}
		rule, text := clip(inLine(h.Rule), partChars), clip(inLine(h.Text), partChars)
		var says string
		switch {
		case h.Decision == execpolicy.Allow:
			says = "a rule allows " + rule
		case h.Doubt != "" && h.Decision == execpolicy.Forbidden:
			says = text + " may be " + rule + ", which a rule forbids: " + h.Doubt
		case h.Doubt != "":
			says = text + " may be " + rule + ", which a rule has you asked about: " + h.Doubt
		case h.Decision == execpolicy.Forbidden:
			says = "a rule forbids " + rule
		default:
			says = "a rule has you asked about " + rule + ", each time"
		}
		if h.Why != "" {
			why := inLine(h.Why)
			if cut := clip(why, whyChars); cut != why && !whole {
				why = cut
				more++
			}
			says += " (" + why + ")"
		}
		fmt.Fprintln(p.w, p.style(says, yellow)+p.style(": "+shortPath(h.At, r.Home), dim))
	}
	return more
}

const rulesShown = 3

const execPolicyUsage = `Usage: kcodex execpolicy list
       kcodex execpolicy review [-fix|-undo]
       kcodex execpolicy remove WORDS...
       kcodex execpolicy check -rules FILE [-rules FILE]... [-pretty] [-resolve-host-executables] -- COMMAND [ARGUMENT]...

list: what you said yes to from now on in this project, as you were asked, and when;
and the rules for commands that somebody wrote, and where.

remove: takes one of the first back, by the words that it begins with, as list has
them: kcodex execpolicy remove make test.

review: goes through the rules that let commands run, with what became of the commands
in the sessions that are left: which rules nobody needs, which let more run than they are
used for, and what you say yes to again and again. It changes nothing. With -fix it
asks you about each that kcodex can do itself, in the file it keeps for you; what
somebody wrote stays as it is. -undo takes the last -fix back.

check: what the rules in FILE say of a command, as JSON: each rule that is about it, and
what comes of them. It is for whoever writes rules; COMMAND does not run. It takes
what codex execpolicy check takes, and prints the same.

It goes by the words as they are given here. A model writes a line for a shell,
where a program may be behind a pipe, in a loop or in quotes, and there are your
other rules, and the commands that only look: kcodex debug asked LINE says what
becomes of that here.
`

// runExecPolicy handles "kcodex execpolicy …".
func runExecPolicy(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) > 0 && args[0] == "list": // Lesson 116
		return runExecPolicyList(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "remove":
		return runExecPolicyRemove(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "review": // Lesson 117
		return runExecPolicyReview(args[1:], stdout, stderr)
	case len(args) == 0 || args[0] != "check":
		fmt.Fprint(stderr, execPolicyUsage)
		return 2
	}
	fs := flag.NewFlagSet("execpolicy check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, execPolicyUsage) }
	var files []string
	add := func(file string) error { files = append(files, file); return nil }
	fs.Func("rules", "a file of rules", add)
	fs.Func("r", "the same", add)
	pretty := fs.Bool("pretty", false, "the JSON on several lines")
	resolve := fs.Bool("resolve-host-executables", false, "/usr/bin/git is git, unless host_executable says otherwise")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if len(files) == 0 || fs.NArg() == 0 {
		fmt.Fprint(stderr, execPolicyUsage)
		return 2
	}
	all := &execpolicy.Policy{}
	for _, file := range files {
		b, err := os.ReadFile(file)
		var p *execpolicy.Policy
		if err == nil {
			p, err = execpolicy.Read(file, string(b))
		}
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		all.Add(p)
	}
	type match struct {
		Prefix execpolicy.Match `json:"prefixRuleMatch"`
	}
	out := struct {
		Rules    []match             `json:"matchedRules"`
		Decision execpolicy.Decision `json:"decision,omitempty"`
	}{Rules: []match{}}
	found, strictest := all.Check(fs.Args(), *resolve)
	for _, m := range found {
		out.Rules = append(out.Rules, match{m})
	}
	out.Decision = strictest
	e := json.NewEncoder(stdout)
	e.SetEscapeHTML(false)
	if *pretty {
		e.SetIndent("", "  ")
	}
	_ = e.Encode(out) // strings: it cannot fail
	return 0
}
