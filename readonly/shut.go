package readonly

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// Lesson 118: what is not to be read, whoever agrees, a command does not read either, as far as its words say
// what it reads. Of one on the list they do: it is not to run. Of any other they name files, and what it does
// with them nobody here knows: it is asked about, by whatever rule it would run, and whoever is asked is told.
// One that names none (python x.py) may read what it likes. That is for a sandbox to hold back, and not for
// whoever reads the command.

// Shut is a file that a command reads, or may read, and that is not to be read.
type Shut struct {
	access.Verdict
	// Sure: that it reads it, or would have read it, is in its words.
	Sure bool `json:"sure,omitempty"`
	// Among: it reads many files, and that this is one of them the program itself says (rg --files). It can be
	// left out.
	Among bool `json:"among,omitempty"`
}

// shuts notes the files that words, of the program prog which runs in dir, have it read: of one that looks around,
// if they name none, that is dir.
func (j *judge) shuts(prog *program, dir string, words []word) {
	named := false
	for _, w := range words {
		if strings.HasPrefix(w.text, "!") { // rg key -g '!config/key': all but that
			if _, err := os.Lstat(in(dir, w.text)); err != nil {
				continue
			}
		}
		if (w.kind == aFile || w.kind == aTree || w.kind == aName) && w.text != "-" {
			named = named || w.names()
			j.sure(in(dir, w.text))
		}
	}
	if !named && slices.ContainsFunc(prog.operands, kind.around) {
		j.sure(dir)
	}
}

// sure notes path, if it is shut: the command reads it.
func (j *judge) sure(path string) bool {
	v := j.Door.Ask(path, access.Read)
	if v.OK || v.Lost != "" { // the command will not find it either
		return false
	}
	j.note(Shut{Verdict: v, Sure: true})
	return true
}

func (j *judge) note(s Shut) {
	if i := slices.IndexFunc(j.shut, func(o Shut) bool { return o.Path == s.Path }); i < 0 {
		j.shut = append(j.shut, s)
	} else if s.Sure {
		j.shut[i].Sure = true
	}
}

// names notes the files that text names, of a command of which no more is known.
func (j *judge) names(text string) {
	if !j.Door.Denies() {
		return
	}
	text = strings.NewReplacer("${PWD}", "$PWD", "${HOME}", "$HOME", "~+", "$PWD").Replace(text)
	apart := func(text string) []string {
		return strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n'\"`<>|;&(){}=,:@", r) })
	}
	words := apart(text)
	if strings.ContainsAny(text, `'"\`) { // con'fig'/key
		words = append(words, apart(strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(text))...)
	}
	for _, w := range strings.Fields(text) {
		if all := braces(w); len(all) > 1 && len(all) < mostFit { // config/{key,app}.yaml
			words = append(words, all...)
		}
	}
	if len(words) > 1 {
		for _, dir := range j.everywhere() {
			if _, err := os.Lstat(in(dir, text)); err == nil { // a name with a blank in it
				words = append(words, text)
				break
			}
		}
	}
	for i, w := range words[:max(0, len(words)-1)] { // (cd config; cat key)
		if w == "cd" || w == "pushd" {
			j.goes(words[i+1])
		}
	}
	slices.Sort(words)
	words = slices.Compact(words)
	for _, dir := range j.everywhere() {
		if v := j.Door.Ask(dir, access.Read); v.Line.Mode == access.Deny {
			j.note(Shut{Verdict: v})
		}
	}
	for _, w := range words[:min(len(words), mostWordsNamed)] {
		for _, home := range []string{"~/", "$HOME/"} {
			if rest, ok := strings.CutPrefix(w, home); ok && j.Env != nil && j.Env("HOME") != "" {
				w = filepath.Join(j.Env("HOME"), rest)
			}
		}
		if w == "" {
			continue
		}
		for _, dir := range j.everywhere() {
			w := strings.ReplaceAll(w, "$PWD", dir)
			at := []string{in(dir, w)}
			if w[0] == '-' && len(w) > 2 { // grep -fconfig/key
				at = append(at, in(dir, w[2:]))
			}
			if strings.ContainsAny(w, "*?[") { // the shell puts what fits there
				fit, _ := filepath.Glob(at[0])
				at = append(at, fit[:min(len(fit), mostFit)]...)
			}
			for _, path := range at {
				if v := j.Door.Ask(path, access.Read); v.Line.Mode == access.Deny && len(j.shut) < mostShut {
					j.note(Shut{Verdict: v})
				}
			}
		}
	}
}

// takes are programs that take along all there is in a folder they are given: to read it under another name is all
// that is left to do then. Of others that are given one (go test ./...) as much may be true, and to ask about them
// each time, in a project with one file that is shut, would teach people to say yes.
var takes = []string{"cp", "mv", "ln", "tar", "gtar", "bsdtar", "zip", "7z", "rsync", "scp", "ditto", "cpio", "pax"}

// into are those of them whose last word is where it all goes: what is in there is not read.
var into = []string{"cp", "mv", "ln", "rsync", "scp", "ditto"}

// goesTo is the option of GNU's cp, mv and ln that says where it all goes, by itself or behind others (-rt out), and
// the folder, if it is glued to it. -S takes what is behind it.
var goesTo = regexp.MustCompile(`^(?:-[^-St]*t|--t[a-z-]*(?:=|$))(.*)`)

// from are the words of a command, but for where it all goes.
func from(words []string) []string {
	name := filepath.Base(words[0])
	if !slices.Contains(into, name) || len(words) < 3 {
		return words
	}
	for i, w := range words[1:] {
		if w == "--" || name != "cp" && name != "mv" && name != "ln" {
			break
		}
		if m := goesTo.FindStringSubmatch(w); m != nil && m[1] == "" && !strings.HasSuffix(w, "=") {
			return slices.Delete(slices.Clone(words), i+1, min(i+3, len(words))) // it, and the folder behind it
		} else if m != nil {
			return words
		}
	}
	return words[:len(words)-1]
}

// taken notes what is in the folders that words name, if one of them is such a program.
func (j *judge) taken(words []string) {
	is := func(w string) bool { return slices.Contains(takes, filepath.Base(w)) }
	if !j.Door.Denies() || !slices.ContainsFunc(words, is) && (len(words) == 0 || filepath.Base(words[0]) != "install") { // and not npm install .
		return
	}
	words = from(words)
	for _, dir := range j.everywhere() {
		for _, w := range words[:min(len(words), mostFit)] {
			path := in(dir, strings.ReplaceAll(w, "$PWD", dir))
			if fi, err := os.Stat(path); w == "" || err != nil || !fi.IsDir() || len(j.shut) >= mostShut {
				continue
			}
			if h := j.Door.Inside(path); h != nil {
				j.note(Shut{Verdict: within(h, path)})
			}
		}
	}
}

// goes notes that what comes now may run in to: a cd of which it is not known whether it gets there, and when.
func (j *judge) goes(to string) {
	for _, dir := range j.everywhere() {
		if to := filepath.Clean(in(dir, to)); len(j.maybe) < mostShut && !slices.Contains(j.maybe, to) {
			j.maybe = append(j.maybe, to)
		}
	}
}

// everywhere are the folders in which the command in hand may run.
func (j *judge) everywhere() []string { return append(slices.Clip(j.dirs), j.maybe...) }

// mostWordsNamed is how many words of a command are looked at: who writes more has a file in there.
const mostWordsNamed = 20_000

// mostFit is how many files that fit a pattern are looked at.
const mostFit = 500

// folders notes what is in the folders that args name, of a program that is on the list and has an option, or a
// word, that is not: grep -r, find -exec. What it is to do with them nobody here knows, but it is no less likely
// to read there than without. Some look around where they are, if nobody names a folder.
func (j *judge) folders(name string, prog *program, args []string) {
	for _, dir := range j.dirs {
		at := []string{}
		for _, a := range args {
			if fi, err := os.Stat(in(dir, a)); a != "" && a[0] != '-' && err == nil && fi.IsDir() {
				at = append(at, a)
			}
		}
		if len(at) == 0 && (name == "grep" || slices.ContainsFunc(prog.operands, kind.around)) {
			at = []string{"."}
		}
		for _, a := range at {
			if h := j.Door.Inside(in(dir, a)); h != nil {
				j.note(Shut{Verdict: within(h, in(dir, a))})
			}
		}
	}
}

// Named are the files that are not to be read and that line names, of which no more is known: what is typed at a
// shell, say.
func Named(line string, p Place) []Shut {
	if p.Door = p.Door.Now(); p.Door == nil {
		return nil
	}
	j := judge{Place: p, dirs: []string{p.Dir}}
	j.names(line)
	j.taken(strings.Fields(strings.NewReplacer(`'`, "", `"`, "").Replace(line)))
	return j.shut
}

// mostShut is how many such files are told of one command.
const mostShut = 8

// trees says why a search, the rg at path run in dir with options, through all there is in the folders at, is
// not to run: something in there is not to be read. Whether it comes by that, rg is asked: it leaves out what the
// project's .gitignore says, and what begins with a dot. If rg does not say, somebody has to.
func (j *judge) trees(rg, dir string, options, at []string) string {
	var first *access.Verdict
	for _, path := range at {
		if h := j.Door.Inside(in(dir, path)); h != nil {
			v := within(h, in(dir, path))
			first = &v
			break
		}
	}
	if first == nil {
		return ""
	}
	if j.Searched != nil && rg != "" {
		names, err := j.Searched(rg, dir, slices.Concat(options, []string{"--files", "--null", "--"}, at))
		if err == nil && len(names) <= mostSearched {
			return j.reads(dir, names, j.Door.Ask)
		}
	}
	return j.comesBy(Shut{Verdict: *first})
}

// mostSearched is how many files of a search are looked at.
const mostSearched = 20_000

// reads says why a command that reads the files names, as they are called from dir, is not to run: some are not to
// be read, says ask.
func (j *judge) reads(dir string, names []string, ask func(string, access.Mode) access.Verdict) string {
	why, n := "", 0
	for _, name := range names {
		if v := ask(in(dir, name), access.Read); !v.OK && v.Lost == "" && n < mostShut {
			why, n = cmp.Or(why, j.comesBy(Shut{v, true, true})), n+1
		}
	}
	return why
}

// within is h, what is in dir: if there is more in there than is looked through, nobody can say which file it is.
func within(h *door.Hidden, dir string) access.Verdict {
	return access.Verdict{What: access.Read, Path: cmp.Or(h.Path, filepath.Join(dir, "…")), Line: h.Line}
}

// comesBy is for a command that reads many files, s one of them.
func (j *judge) comesBy(s Shut) string {
	j.note(s)
	j.told = "it comes by what is not to be read"
	return "it comes by " + s.Path + ", which is not to be read"
}

// gitShuts notes the files that words, of a git command which runs in dir, have it show: as they are, or as they
// were in some commit (HEAD:config/key). top is the folder of the repository.
func (j *judge) gitShuts(dir, top string, words []word) {
	j.sure(dir)
	var revs []string
	for _, w := range words {
		if w.kind == aRev && w.text != "" {
			revs = append(append(revs, w.text), ends(w.text)...)
		}
	}
	for _, rev := range revs {
		if _, file, ok, _ := cut(rev); ok {
			for p := range strings.SplitSeq(file, ":") { // :0:a.md too
				if p != "" && (p[0] == '!' || p[0] == '^') { // :!a.md: all but that
					continue
				}
				if i := strings.IndexByte(p, ')'); i > 0 && p[0] == '(' { // :(top)a.md
					if strings.Contains(p[:i], "exclude") {
						continue
					}
					p = p[i+1:]
				}
				if p = strings.TrimLeft(p, "/"); p != "" && !j.sure(in(top, p)) {
					j.sure(in(dir, p))
				}
			}
			continue
		}
		j.sure(in(dir, rev))
	}
}

// ends are the two that A..B and A...B are about, and what ^A, A^! and A^- are; nil: rev is none of these, or the
// .. in it is one of a path.
func ends(rev string) []string {
	rev = strings.TrimPrefix(rev, "^")
	if at := isParents.FindStringIndex(rev); at != nil {
		return []string{rev[:at[0]]}
	}
	for _, dots := range []string{"...", ".."} {
		if a, b, ok := strings.Cut(rev, dots); ok {
			return []string{cmp.Or(a, "HEAD"), cmp.Or(b, "HEAD")}
		}
	}
	return []string{rev}
}

var isParents = regexp.MustCompile(`\^(!|@|-[0-9]*)$`)

// byNumber says why a git command that prints what is in files has to be asked about, in a repository that has in
// it what is not to be read: each file there is has a number, and so has each folder, and what is printed by that
// says nowhere which it is, or only what it is called in there.
func (j *judge) byNumber(git, dir, top, sub string, words []word) string {
	if !slices.Contains(prints, sub) || len(words) == 0 {
		return ""
	}
	h := j.Door.Inside(top)
	if h == nil {
		return ""
	}
	for _, w := range words {
		if w.kind == aPretty && isRaw.MatchString(w.text) {
			j.comesBy(Shut{Verdict: within(h, top)})
			j.told = "a tag may be on a file that is not to be read"
			return short(w.text) + " prints what a tag is on: it may be a file that is not to be read"
		}
		if w.kind == aRev && w.text != "" && j.isNumber(git, dir, w.text, sub == "diff") {
			j.comesBy(Shut{Verdict: within(h, top)})
			j.told = "it may be a file, by its number, that is not to be read"
			return short(w.text) + " is no commit: it may be a file, by its number, that is not to be read"
		}
	}
	return ""
}

// prints are what git prints files with.
var prints = []string{"show", "cat-file", "diff", "log", "blame", "for-each-ref"}

// isRaw is in a format with which git for-each-ref prints all of what a tag is on.
var isRaw = regexp.MustCompile(`%\(\*?raw\)`)

// isNumber says whether rev is a file, or something a file is in, by what is no path from the top of a commit.
// folders: what is in a folder is shown too, and not only what it has in it.
func (j *judge) isNumber(git, dir, rev string, folders bool) bool {
	is := func(rev string) string {
		if j.Object == nil {
			return "?"
		}
		return j.Object(git, dir, rev)
	}
	revs := []string{rev}
	if is(rev) == "" { // no one thing: two, or a file here
		revs = ends(rev)
	}
	return slices.ContainsFunc(revs, func(rev string) bool {
		what := is(rev)
		if what == "" || what == "commit" || what == "tree" && !folders {
			return false
		}
		commit, _, ok, _ := cut(rev)
		return !ok || commit != "" && is(commit) != "commit" || what != "blob" // gitShuts has looked at HEAD:config/key
	})
}

// IsShut are the files in parts that are not to be read, those first that one of them surely reads.
func IsShut(parts []Part) (all []Shut) {
	for _, p := range parts {
		for _, s := range p.Shut {
			if i := slices.IndexFunc(all, func(o Shut) bool { return o.Path == s.Path }); i < 0 {
				all = append(all, s)
			} else if s.Sure {
				all[i].Sure = true
			}
		}
	}
	sure := slices.DeleteFunc(slices.Clone(all), func(s Shut) bool { return !s.Sure })
	return append(sure, slices.DeleteFunc(all, func(s Shut) bool { return s.Sure })...)
}
