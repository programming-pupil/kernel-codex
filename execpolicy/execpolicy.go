// Package execpolicy holds the rules the user writes for the commands a model may run
// (Lesson 115): which run without a question, which are asked about every time, and which do
// not run at all.
//
//	prefix_rule(
//	    pattern = ["git", "push"],
//	    decision = "forbidden",
//	    justification = "the user pushes: say that it is ready",
//	    match = ["git push origin main"],
//	    not_match = ["git pull"],
//	)
//
// The files are Codex's (codex-rs/execpolicy), in Starlark, so that one copied from
// ~/.codex/rules does here what it does there. What Starlark is for, and how much of it, is
// said in read.go.
//
// There are two sorts of rules, and where it is not clear whether one is about a command,
// they go opposite ways:
//
//   - to allow is to prove. Allow takes the words of a command that is known to the letter
//     (shellsplit.Split), and the program as the rule writes it;
//   - to forbid, or to ask, is to hunt. Stops looks at whatever may be in the line
//     (shellsplit.Hunt), goes by the program's name wherever it lies, and by an option
//     wherever it stands, and says so if a command may be what the rule means: then somebody
//     has to look at it.
//
// Of all the rules that are about a command the strictest counts, whoever wrote it and
// wherever it stands. So files can be put together without one knowing of the other.
//
// It is about how a command is written, and no wall around a program: make push, or a script
// the model wrote, runs what it wants. What a program can do, a sandbox says (Lesson 120).
package execpolicy

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

// Decision is what a rule says of a command.
type Decision string

const (
	Allow     Decision = "allow"     // it runs, and nobody is asked
	Prompt    Decision = "prompt"    // the user is asked, each time
	Forbidden Decision = "forbidden" // it does not run, whoever is asked
)

// strict is how strict d is.
func (d Decision) strict() int { return slices.Index([]Decision{Allow, Prompt, Forbidden}, d) }

// Strictest is the one of a and b that counts.
func Strictest(a, b Decision) Decision {
	if b.strict() > a.strict() {
		return b
	}
	return a
}

// Rule is about the commands that begin with the words of Pattern.
type Rule struct {
	Pattern  [][]string // for each place, the words that may stand there
	Decision Decision
	Why      string // the justification: for the user, and, of what is forbidden, for the model
	AnyCase  bool   // Git is git (canonical_matching)
	File     string
	Line     int
}

// String is the words: git push, gh pr view|list.
func (r *Rule) String() string {
	at := make([]string, len(r.Pattern))
	for i, words := range r.Pattern {
		all := make([]string, len(words))
		for j, w := range words {
			all[j] = quoted(w)
		}
		at[i] = strings.Join(all, "|")
	}
	return strings.Join(at, " ")
}

// At is where the rule stands: default.rules:3.
func (r *Rule) At() string {
	if r.Line == 0 {
		return r.File
	}
	return fmt.Sprintf("%s:%d", r.File, r.Line)
}

// Words is a command of those words, as one would write it.
func Words(words []string) string {
	all := make([]string, len(words))
	for i, w := range words {
		all[i] = quoted(w)
	}
	return strings.Join(all, " ")
}

// quoted is w as it would be written in a command.
func quoted(w string) string {
	if w != "" && !strings.ContainsAny(w, " \t\n|'\"\\$`;&<>()*?[]{}#~!") {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

// Policy is the rules of some files. The zero value has none; so has nil.
type Policy struct {
	Rules []*Rule
	// Paths are, by a program's name, the files that are that program (host_executable).
	Paths map[string][]string
	// Ignored is what the files say that kcodex does not go by.
	Ignored []string
}

// Add puts the rules of more to p's. What more says of where a program is, replaces what p
// says of it.
func (p *Policy) Add(more *Policy) {
	p.Rules = append(p.Rules, more.Rules...)
	for name, paths := range more.Paths {
		if p.Paths == nil {
			p.Paths = map[string][]string{}
		}
		p.Paths[name] = paths
	}
	p.Ignored = append(p.Ignored, more.Ignored...)
}

// Clone is p for somebody else to keep: what is added to one is not in the other.
func (p *Policy) Clone() *Policy {
	if p == nil {
		return nil
	}
	c := &Policy{}
	c.Add(p)
	return c
}

// Has says whether there is a rule with one of ds.
func (p *Policy) Has(ds ...Decision) bool {
	return p != nil && slices.ContainsFunc(p.Rules, func(r *Rule) bool { return slices.Contains(ds, r.Decision) })
}

// begins says whether args begin with r's words. byName: the program is known to be the one of
// its name, wherever it lies.
func (r *Rule) begins(args []string, byName bool) bool {
	if len(args) < len(r.Pattern) {
		return false
	}
	for i, words := range r.Pattern {
		if fits := r.among(words, args[i]) || i == 0 && byName && r.among(words, path.Base(args[0])); !fits {
			return false
		}
	}
	return true
}

func (r *Rule) among(words []string, arg string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return w == arg || r.AnyCase && strings.EqualFold(w, arg) })
}
