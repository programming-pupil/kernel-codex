// Package remember is what comes of a yes from now on (Lesson 116): the user is asked about one
// command, and answers for all that are like it. How much that is, is worked out here, for
// them to read before they say so, and kept in a file that they can take it out of again.
//
//	git commit -m "free shipping from 88"   the command that is asked about
//	git commit                              what is kept: what follows it, a rule cannot say
//
// The words are cut off by a table, Default. The model has no say in it, though Codex asks it
// to propose some: who wants to get past a door does not write their own pass.
//
// What is kept is a rule as the user would write it (package execpolicy), and as little as
// that can it see into what a program does.
package remember

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/execpolicy"
)

// Table is for which commands, and how much of them. Make one with Parse, or take Known. The
// zero Table has none, and nobody is offered to say yes from now on.
type Table struct{ rows []*row }

// row is one line.
type row struct {
	words   []string         // … …… and <file> among them
	among   map[string]takes // the options of the line itself, which are kept
	free    map[string]takes // those that may follow
	long    bool             // some of its options have one dash and a name: -run, so -am is not -a -m
	args    args
	project bool // what it runs is in the project's files
	more    []string
	other   []string
}

// takes is what an option does with what stands behind it.
type takes int

const (
	nothing takes = iota
	value         // in the same word, or the next
	perhaps       // in the same word, or there is none
)

// args is which of the words that follow are for a program of the project's.
type args int

const (
	none    args = iota
	behind       // -- <args>: what stands behind a --
	operand      // [--] <args>: that, and what is no option
	every        // <args>
)

const (
	aWord = "…"
	words = "……"
	aFile = "<file>"
)

// Known is Default, parsed.
var Known = func() *Table {
	t, err := Parse(Default)
	if err != nil {
		panic(err) // a test parses it too
	}
	return t
}()

// Parse reads a table as Default is written. Of two lines that a command fits, the one with
// more words counts, and of two with as many, the first.
func Parse(table string) (*Table, error) {
	t := &Table{}
	var errs []error
	for line := range strings.Lines(table) {
		if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
			continue
		}
		var err error
		if may, ok := strings.CutPrefix(line, "+"); ok {
			err = t.parseFree(may)
		} else {
			err = t.parseRow(line)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", line, err))
		}
	}
	slices.SortStableFunc(t.rows, func(a, b *row) int { return b.exact() - a.exact() })
	return t, errors.Join(errs...)
}

func (t *Table) parseRow(line string) (err error) {
	r := &row{free: map[string]takes{}}
	line, r.project = strings.CutPrefix(line, "*")
	cells := strings.Split(line, "|")
	if len(cells) != 4 {
		return errors.New("want: words | options among them | what may follow | another command")
	}
	r.words, r.more, r.other = strings.Fields(cells[0]), strings.Fields(cells[2]), strings.Fields(cells[3])
	if n := len(r.words) - 1; n > 0 && r.words[n] == "<args>" {
		r.words, r.args = r.words[:n], every
		switch r.words[n-1] {
		case "--":
			r.words, r.args = r.words[:n-1], behind
		case "[--]":
			r.words, r.args = r.words[:n-1], operand
		}
	}
	switch {
	case len(r.words) == 0:
		return errors.New("want the name of a program")
	case strings.HasSuffix(r.words[0], aWord):
		return errors.New("any program is no line") // it would be all there is
	case slices.ContainsFunc(r.words[:len(r.words)-1], func(w string) bool { return strings.HasSuffix(w, words) }):
		return errors.New("…… is the last, if it is there")
	case len(r.more) == 0:
		return errors.New("want something that may follow: it is what the user is shown")
	}
	r.among, err = r.parseOptions(map[string]takes{}, cells[1])
	t.rows = append(t.rows, r)
	return err
}

// parseFree adds options to those that may follow in the lines above.
func (t *Table) parseFree(line string) error {
	to, options, _ := strings.Cut(line, "|")
	for which := range strings.SplitSeq(to, ",") {
		words, found := strings.Fields(which), false
		for _, r := range t.rows {
			if len(words) > 0 && len(words) <= len(r.words) && slices.Equal(words, r.words[:len(words)]) {
				found = true
				if _, err := r.parseOptions(r.free, options); err != nil {
					return err
				}
			}
		}
		if !found {
			return fmt.Errorf("there is no line above for %q", strings.TrimSpace(which))
		}
	}
	return nil
}

func (r *row) parseOptions(into map[string]takes, options string) (map[string]takes, error) {
	for _, o := range strings.Fields(options) {
		name, t := strings.TrimSuffix(o, "="), nothing
		if name != o {
			t = value
		}
		if n, ok := strings.CutSuffix(o, "[=]"); ok {
			name, t = n, perhaps
		}
		if !dashed(name) || strings.Contains(name, "=") {
			return nil, fmt.Errorf("%q is no option", o)
		}
		into[name] = t
		r.long = r.long || name[1] != '-' && len(name) > 2
	}
	return into, nil
}

// exact is how many of r's words are those of a command, to the letter.
func (r *row) exact() (n int) {
	for _, w := range r.words {
		if !strings.HasSuffix(w, aWord) && w != aFile {
			n++
		}
	}
	return n
}

// Cut is how much of a command is kept.
type Cut struct {
	Words []string
	// Project: what it runs is in the project's files, and may be something else tomorrow.
	Project bool
	// More is a command the rule is about, which goes on behind Words, and Other one that it
	// is not about; nil: there is none that says anything.
	More, Other []string
}

// Cut is how much of the command args, all of them known, a yes from now on would be about.
// why, if it is not "", is why there is none.
func (t *Table) Cut(args []string) (c Cut, why string) {
	if t == nil || len(t.rows) == 0 || len(args) == 0 {
		return Cut{}, "there is no table to go by"
	}
	named := slices.ContainsFunc(t.rows, func(r *row) bool { return r.words[0] != aFile && path.Base(r.words[0]) == path.Base(args[0]) })
	for _, r := range t.rows {
		base, n, unknown := r.reaches(args)
		switch {
		case base == 0, r.words[0] == aFile && named: // ./gradlew publish is no script like any other
			continue
		case unknown != nil: // it is this line, but for that: git -c core.pager=… commit
			return Cut{}, args[0] + " " + shown(unknown[0]) + notHere
		}
		c = Cut{Words: slices.Clone(args[:n]), Project: r.project}
		if slices.ContainsFunc(c.Words, unreadable) {
			return Cut{}, "there is something in it that is not to be seen"
		}
		if keyed(c.Words) { // Lesson 117
			return Cut{}, "there may be a key in it"
		}
		c.More, c.Other = r.examples(c.Words, base)
		return c, ""
	}
	return Cut{}, t.missing(args)
}

// Allowed is the rule in p, rules that were kept, that lets a command run whose words are args:
// the one that would be kept for it, too. So it is a little less than the rule says by itself:
// make test does not let make test deploy run, nor go test go test -exec. And what somebody
// wrote into the file by hand that is no cut of t's, npm for one, lets nothing run: it belongs in
// one of the user's own files.
func (t *Table) Allowed(p *execpolicy.Policy, args []string, text string) (h execpolicy.Hit, ok bool) {
	if !p.Has(execpolicy.Allow) {
		return h, false
	}
	cut, why := t.Cut(args)
	if why != "" {
		return h, false
	}
	p = p.Clone()
	p.Rules = slices.DeleteFunc(p.Rules, func(r *execpolicy.Rule) bool { return len(r.Pattern) != len(cut.Words) })
	return p.Allowed(args, text)
}

// Whole says whether r, a rule that was kept, lets everything run that it is about: it would be
// kept for each of these, in just these words. What kcodex wrote is so; npm, by somebody's hand,
// is not.
func (t *Table) Whole(r *execpolicy.Rule) bool {
	all := [][]string{nil}
	for _, words := range r.Pattern {
		var longer [][]string
		for _, args := range all {
			for _, w := range words {
				longer = append(longer, append(slices.Clone(args), w))
			}
		}
		if all = longer; len(all) > 100 {
			return false
		}
	}
	return !r.AnyCase && !slices.ContainsFunc(all, func(args []string) bool {
		cut, why := t.Cut(args)
		return why != "" || len(cut.Words) != len(args)
	})
}

// unreadable says whether w would not stand in a line as it is: the user has to see what they
// agree to.
func unreadable(w string) bool {
	return w == "" || strings.IndexFunc(w, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0
}

// reaches is how many of args r's words take up, and how many are to be kept, with what follows
// them and is another thing each time; 0: args are another command. unknown are the words from
// the first on that r knows nothing of, and not that word alone: it may be "".
func (r *row) reaches(args []string) (base, keep int, unknown []string) {
	if !runs(r.words[0], args[0]) {
		return 0, 0, nil
	}
	n := 1
	for _, want := range r.words[1:] {
		for n < len(args) && !is(want, args[n]) {
			if !dashed(args[n]) {
				return 0, 0, nil
			}
			takes := r.option(r.among, args[n:])
			if takes == 0 && unknown == nil {
				unknown = args[n:]
			}
			n += max(takes, 1)
		}
		if n >= len(args) {
			return 0, 0, nil
		}
		n++
	}
	if unknown != nil {
		return n, n, unknown
	}
	keep, unknown = r.follows(args, n)
	return n, keep, unknown
}

// follows looks at what stands behind the first n of args, which are r's words.
func (r *row) follows(args []string, n int) (keep int, unknown []string) {
	last := r.words[len(r.words)-1]
	keep, theirs, over := n, r.args == every, false // over: no option is behind it, whatever it looks like
	for i := n; i < len(args); {
		a := args[i]
		switch {
		case theirs || r.args == operand && !dashed(a):
			i++
			if dashed(a) && !strings.Contains(a, "=") && i < len(args) && !dashed(args[i]) {
				i++ // it may be the option's
			}
			if dashed(a) || !plain(a) {
				keep = i
			}
		case a == "--" && !over:
			if r.args == none && strings.HasSuffix(last, words) && i+1 < len(args) {
				return keep, args[i:] // behind it make has targets, too
			}
			theirs, over = r.args != none, true
			i++
		case dashed(a) && !over:
			takes := r.option(r.free, args[i:])
			if takes == 0 {
				takes = r.option(r.among, args[i:])
				keep = i + takes
			}
			if takes == 0 {
				return keep, args[i:]
			}
			i += takes
		case strings.HasSuffix(last, words):
			if !is(last, a) {
				return keep, args[i:] // make test PY=sh
			}
			i++
			keep = i
		case a == "-", strings.HasPrefix(a, "@"), strings.Contains(a, "://"): // more options are in @args.txt; https://… is of whatever project
			return keep, args[i:]
		default:
			i++
		}
	}
	return keep, nil
}

// option is how many words the option takes up that args begin with, itself among them, if it is
// one of known; 0: it is not. So is one that has what comes through the pipe for its value: with
// make -f - the targets are from there, and not from a file of the project's.
func (r *row) option(known map[string]takes, args []string) int {
	a := args[0]
	next := 0 // for an option that wants the next word
	if len(args) > 1 && args[1] != "-" {
		next = 2
	}
	if t, ok := known[a]; ok {
		if t == value {
			return next
		}
		return 1
	}
	if name, v, has := strings.Cut(a, "="); has {
		if t, ok := known[name]; ok {
			if t == nothing || v == "-" {
				return 0
			}
			return 1
		}
	}
	if a[1] == '-' || r.long {
		return 0
	}
	for i := 1; i < len(a); i++ { // several in one: -am x, -j4
		switch t, ok := known["-"+a[i:i+1]]; {
		case !ok || a[i+1:] == "-":
			return 0
		case t != nothing && i+1 < len(a):
			return 1 // the rest of it is its value
		case t == value:
			return next
		}
	}
	return 1
}

// dashed says whether a looks like an option.
func dashed(a string) bool { return len(a) > 1 && a[0] == '-' }

// plain says whether a is the path of a file, or a number: not what could tell a program what to
// do. flush is not plain, nor mode=drop, nor "drop it".
func plain(a string) bool {
	return (strings.ContainsAny(a, "./") || a != "" && unicode.IsDigit(rune(a[0]))) &&
		!strings.ContainsFunc(a, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-/+,", r)
		})
}

// shown is a without its value, which may be long, or secret.
func shown(a string) string {
	name, _, has := strings.Cut(a, "=")
	switch {
	case has:
		name += "="
	case a == "":
		return "''"
	}
	return name
}

// runs says whether program, the first word of a command, is the one of a line: by its name, or
// by its path from there, as .venv/bin/python is. The path is kept with it.
//
// A <file> is a script: ./check, or tools/check.sh. What lies in some bin without a suffix is
// a program somebody installed there, .venv/bin/pip for one, and may run anything.
func runs(want, program string) bool {
	if want == program {
		return want != aFile
	}
	if !strings.Contains(program, "/") || !filepath.IsLocal(program) {
		return false
	}
	if want == aFile {
		return path.Ext(program) != "" || !strings.Contains(path.Clean(program), "/")
	}
	return want == path.Base(program)
}

// is says whether a may stand where want does. go run example.test/gen@latest is no program of
// the project's, and another one each week.
func is(want, a string) bool {
	elsewhere := a == "" || a[0] == '-' || strings.Contains(a, "://")
	switch these, some := strings.CutSuffix(want, words); {
	case want == aWord || want == words:
		return !elsewhere && !strings.ContainsAny(a, "=@")
	case want == aFile:
		return !elsewhere && strings.ContainsAny(a, "./") && filepath.IsLocal(a)
	case some: // (clean,test)……
		return slices.Contains(strings.Split(strings.Trim(these, "()"), ","), a)
	}
	return want == a
}

// examples are a command that goes on behind kept, and another one. base is how many of kept are
// r's words.
func (r *row) examples(kept []string, base int) (more, other []string) {
	more = append(slices.Clone(kept), r.more...)
	with := func(n int, w string) []string { return append(slices.Clone(kept[:n]), w) }
	spare := func(words ...string) string {
		return words[max(0, slices.IndexFunc(words, func(w string) bool { return !slices.Contains(kept, w) }))]
	}
	switch i := slices.Index(r.words, aWord); {
	case len(kept) > base && (dashed(kept[base]) || plain(kept[base])): // deploy.sh --dry-run, and not deploy.sh
		return more, slices.Clone(kept[:base])
	case r.args != none && len(kept) > base: // manage.py test, and not manage.py reset
		return more, with(base, spare("reset", "clean"))
	case r.args == every && len(r.other) == 0:
		return more, with(base, "--force")
	case r.words[len(r.words)-1] == words: // one more target
		return more, with(len(kept), spare(r.other[0], "clean", "install"))
	case i > 0 && len(r.other) == 1: // another script
		return more, append(slices.Clone(r.words[:i]), spare(r.other[0], "clean"))
	}
	return more, slices.Clone(r.other)
}

// notHere is why there is no line, behind what there is none for.
const notHere = " is not on the list of what one can say yes to for good"

// missing is why there is no line for args: of a program that has some, the word behind it is
// in the way, as in git push.
func (t *Table) missing(args []string) string {
	if len(args) > 1 && slices.ContainsFunc(t.rows, func(r *row) bool { return r.words[0] == args[0] }) {
		return args[0] + " " + shown(args[1]) + notHere
	}
	return args[0] + notHere
}
