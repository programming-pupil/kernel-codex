// Package readonly says of a command line whether all it does is look, so that
// nobody has to be asked before it runs (Lesson 111).
//
// That has to be proved. A command is let through if shellsplit understood every
// character of it, each program in it is on a list with every option it has, and
// each file it reads is one the model may read without asking. Whatever is not
// known is asked about: a list of what is bad would have to be complete, and none
// ever was. sort only sorts; sort --compress-program runs a program.
//
// It saves questions. It is no wall: it reads the command, and not what the program
// then does. Codex had such a list from July 2025 to August 2026
// (shell-command/src/command_safety/is_safe_command.rs), mended it again and again,
// and took it out once its sandbox could hold what a wrong guess lets through.
package readonly

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Place is what a command meets where it runs: what else decides what its words
// will do.
type Place struct {
	// Dir is where it starts, absolute.
	Dir string
	// Roots are the directories that may be read without asking, with all there is
	// in them.
	Roots []string
	// Env is its environment.
	Env func(name string) string
	// Aliases are what the shell puts in the place of a command's name; Anywhere are
	// the words it puts something else for wherever they stand (zsh: alias -g).
	// Functions are names of functions there. A shell looks at all of them before it
	// looks for a program.
	Aliases   map[string]string
	Anywhere  []string
	Functions map[string]bool
	// Names are those of all there is in Env, and Git asks git, the program at path, what it
	// would meet in dir, with that environment: gitrepo.Git's Look. Without it, every git
	// command is asked about. Who lets one run gives it gitrepo.Calm too (Lesson 112).
	Names []string
	Git   func(path, dir string) (gitrepo.Repo, error)
	// Shown asks it which files a command shows the contents of: gitrepo.Git's Shown.
	Shown func(path, dir string, options, rest []string) ([]string, error)
	// Door says what is not to be read; nil: nothing. Searched asks rg, the program at path, which
	// files it would read, run in dir with args. Without it, a search through a folder that has in
	// it what is not to be read is asked about. Object asks git what word is for it: gitrepo.Git's Object.
	// Lesson 118.
	Door     *door.Door
	Searched func(path, dir string, args []string) ([]string, error)
	Object   func(path, dir, word string) string
	// Unknown, if not "", is why all this cannot be known: nothing is let through.
	Unknown string
}

// Part is one command of a line, and why it has to be asked about.
type Part struct {
	Text string `json:"text"`
	Why  string `json:"why,omitempty"` // "": nobody need be asked, for it only looks, or has a Rule
	// Found is what the repository has git start, if that is why: Lesson 112.
	Found []gitrepo.Found `json:"found,omitempty"`
	// Rule is where the rule stands that lets it run, if it does more than look: nobody
	// would be asked about it by itself. Lesson 115.
	Rule string `json:"rule,omitempty"`
	// Shut are the files it reads, or names, that are not to be read. Then there is a Why. Lesson 118.
	Shut []Shut `json:"-"`

	git  bool
	told string // Why, for the model, if there is more in it than the model wrote
}

// NotListed is why a command is asked about whose name is not on the list, behind that
// name: nothing more is known.
const NotListed = " is not known to only look"

// Judge takes line apart and says of each part whether it only looks, at place p. All
// of them have to (Free), or the line is asked about. What comes after something that
// was not understood is one part, the last. nil: there is no list to go by.
func (l *List) Judge(line string, p Place) []Part {
	if l == nil || len(l.programs) == 0 {
		return nil
	}
	s := shellsplit.Split(line)
	p.Door = p.Door.Now()
	j := judge{list: l, Place: p, dirs: []string{p.Dir}}
	if p.Unknown != "" && p.Door == nil {
		return []Part{{Text: line, Why: p.Unknown}}
	}
	var parts []Part
	for i, c := range s.Commands {
		var next shellsplit.Op
		if i+1 < len(s.Commands) {
			next = s.Commands[i+1].After
		}
		j.found, j.told, j.shut, j.read = nil, "", nil, false
		why := j.command(c, next)
		if p.Door != nil { // Lesson 118
			if c.Args[0] == "cd" && why != "" && len(c.Args) == 2 {
				j.goes(c.Args[1])
			}
			if !j.read && why != "" || len(j.maybe) > 0 {
				for _, a := range c.Args {
					j.names(a)
				}
				j.taken(c.Args)
			}
			if len(j.shut) > 0 && why == "" {
				why = j.shut[0].Because()
			}
		}
		parts = append(parts, Part{Text: c.Text, Why: why, Found: j.found, Shut: j.shut, git: c.Args[0] == "git", told: j.told})
	}
	if s.Rest != nil {
		j.shut = nil
		j.names(s.Rest.Text)
		if words := strings.Fields(strings.NewReplacer(`'`, "", `"`, "").Replace(s.Rest.Text)); p.Door != nil && len(words) > 0 {
			j.taken(words)
			if prog, n := l.find(words); prog != nil && words[0] != "git" {
				j.folders(words[0], prog, words[n:])
			}
		}
		parts = append(parts, Part{Text: s.Rest.Text, Why: s.Rest.Why, Shut: j.shut})
	}
	if p.Unknown != "" { // whatever cat is there, its words are what they are
		return []Part{{Text: line, Why: p.Unknown, Shut: IsShut(parts)}}
	}
	return parts
}

// Given says whether the command args looks at nothing but what it is given: its words, and
// what comes in. It names no file, and is none of those that look around where they are then,
// as ls does, and rg. So whatever came before it in the line, it only looks still: Judge saw
// the files as they were before. Lesson 115.
//
// piped says whether what comes in is a pipe: behind one, rg reads that, if it is told no place to
// look, and not what is there. Lesson 116.
func (l *List) Given(args []string, piped bool) bool {
	p, n := l.find(args)
	if p == nil || args[0] == "git" {
		return false
	}
	if stdin := piped && n == 1 && args[0] == "rg"; !stdin && slices.ContainsFunc(p.operands, kind.around) { // rg --files has n = 2
		return false
	}
	words, why := p.read(args[n:])
	return why == "" && !slices.ContainsFunc(words, func(w word) bool { return w.text != "-" && (w.kind == aFile || w.kind.around()) })
}

func (k kind) around() bool { return k == aName || k == aTree || k == aRev || k == aGlob }

// Git says whether one of parts is a git command: then gitrepo.Calm belongs in the
// environment of the line.
func Git(parts []Part) bool {
	return slices.ContainsFunc(parts, func(p Part) bool { return p.git })
}

// Free says whether there is nothing in parts to ask about.
func Free(parts []Part) bool {
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(p Part) bool { return p.Why != "" })
}

type judge struct {
	Place
	list *List
	dirs []string // where the next command may run
	from string   // where it runs if the cd before it failed; "": it does not run then

	found []gitrepo.Found         // why the command in hand is asked about, if that is it
	told  string                  // Part.told of it
	repos map[string]gitrepo.Repo // by the directory they were looked for from

	// Lesson 118.
	shut  []Shut   // what the command in hand reads, or names, that is not to be read
	read  bool     // what it reads is known from its words
	maybe []string // where it may run besides, for there is a cd before it that is not understood
}

// builtin are the commands a shell has itself: no file is one.
var builtin = []string{"cd", "pwd", "echo", "printf", "true", "false", "type", "command"}

// command says why c has to be asked about; "": it only looks. next is what follows
// it.
func (j *judge) command(c shellsplit.Command, next shellsplit.Op) string {
	if c.After != shellsplit.And && j.from != "" {
		j.dirs, j.from = append(j.dirs, j.from), ""
	}
	args := c.Args
	if c.Pattern != "" && args[0] != "git" {
		return c.Pattern
	}
	for _, a := range args {
		if slices.Contains(j.Anywhere, a) {
			return a + " stands for something else here (alias -g)"
		}
	}
	name := args[0]
	if strings.Contains(name, "/") {
		return name + " is a program by its path"
	}
	if put, ok := j.Aliases[name]; ok {
		if args = expand(args, put); args == nil {
			return name + " is an alias here, for " + put
		}
	}
	if j.Functions[name] {
		return name + " is a function here"
	}
	if name == "cd" {
		return j.cd(c, args, next)
	}
	if name == "git" {
		return j.git(args)
	}
	prog, n := j.list.find(args)
	if prog == nil {
		return name + NotListed
	}
	if name == "grep" && j.Env("GREP_OPTIONS") != "" {
		return "GREP_OPTIONS says what else grep does"
	}
	if !slices.Contains(builtin, name) {
		if why := j.who(name); why != "" {
			return why
		}
	}
	args = args[n:]
	if name == "rg" {
		more, why := rgConfig(j.Env("RIPGREP_CONFIG_PATH"))
		if why != "" {
			return why
		}
		args = append(more, args...)
	}
	words, why := prog.read(args)
	if why != "" {
		if j.Door != nil {
			j.folders(name, prog, args)
		}
		return name + ": " + why
	}
	if j.read = true; j.Door != nil { // all of it first: another word may be why it is asked about
		for _, dir := range j.dirs {
			j.shuts(prog, dir, words)
		}
	}
	if j.Door != nil && len(j.shut) == 0 && slices.Contains(prog.operands, aTree) { // wherever that is: to be outside is one more reason to ask
		for _, dir := range j.dirs {
			if why := j.searches(prog, c, dir, args, words); why != "" {
				return why
			}
		}
	}
	for _, dir := range j.dirs {
		if real, err := filepath.EvalSymlinks(dir); err != nil || !j.inside(real) {
			return "it runs in " + dir + ", outside the working directory"
		}
		for _, w := range words {
			if why := j.word(dir, w); why != "" {
				return why
			}
		}
	}
	return ""
}

// searches is trees for rg, which reads what comes in if it is told no place to look and there is a pipe.
func (j *judge) searches(prog *program, c shellsplit.Command, dir string, args []string, words []word) string {
	var at, options []string
	for _, w := range words {
		if w.kind == aTree && w.names() {
			at = append(at, w.text)
		}
	}
	if len(at) == 0 {
		if c.After == shellsplit.Pipe {
			return ""
		}
		at = []string{"."}
	}
	all, _ := prog.apart(args)
	for _, o := range all {
		options = append(options, o.words...)
	}
	path, _ := j.where(c.Args[0])
	return j.trees(path, dir, options, at)
}

// expand is args with put, which an alias stands for, in the place of the first of
// them; nil: that is more than the same program with some options, as ls is for
// "ls -G" nearly everywhere.
func expand(args []string, put string) []string {
	l := shellsplit.Split(put)
	if l.Rest != nil || len(l.Commands) != 1 || l.Commands[0].Args[0] != args[0] || strings.TrimRight(put, " \t") != put { // a blank at the end: the next word may be one too
		return nil
	}
	return append(slices.Clone(l.Commands[0].Args), args[1:]...)
}

// cd is the cd a line begins with: every other one leaves open where the commands
// behind it run.
func (j *judge) cd(c shellsplit.Command, args []string, next shellsplit.Op) string {
	switch {
	case c.After != "" || next != shellsplit.And:
		return "cd, but not at the beginning, with && behind it"
	case len(args) != 2 || args[1] == "" || strings.ContainsRune("-+", rune(args[1][0])):
		return "cd to what is no directory's name"
	case j.Env("CDPATH") != "":
		return "cd, and CDPATH says where else to look"
	case j.Functions["chpwd"]:
		return "cd, and there is a chpwd for it to call"
	}
	to := in(j.Dir, args[1]) // what runs there says so itself, if it is outside
	// The shell goes up from a link by its name; who opens a file, by where it is.
	a, err := filepath.EvalSymlinks(to)
	b, err2 := filepath.EvalSymlinks(filepath.Clean(to))
	if err != nil || err2 != nil || a != b {
		return "cd to a directory that is not there, or to two at once"
	}
	j.dirs, j.from = []string{a}, j.Dir
	return ""
}

// rgConfig are the options in the file that RIPGREP_CONFIG_PATH names: one to a line.
func rgConfig(path string) (args []string, why string) {
	if path == "" {
		return nil, ""
	}
	if !filepath.IsAbs(path) {
		return nil, "RIPGREP_CONFIG_PATH is another file in each directory"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "" // rg says so, and goes on without
	}
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
			args = append(args, line)
		}
	}
	return args, ""
}

// who says what is wrong with the file that is the program called name: one that is
// where the model may write is not what its name says.
func (j *judge) who(name string) string {
	_, why := j.where(name)
	return why
}

// where is that file, if nothing is wrong with it; "": there is none.
func (j *judge) where(name string) (path, why string) {
	if j.Env("PATH") == "" { // bash looks in a few places then, . among them
		return "", "there is no PATH"
	}
	for _, dir := range filepath.SplitList(j.Env("PATH")) {
		if !filepath.IsAbs(dir) {
			return "", "PATH has a directory that is another one everywhere"
		}
		path := filepath.Join(dir, name)
		if fi, err := os.Stat(path); err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || j.inside(path) || j.inside(real) {
			return "", name + " is " + path + ", a program of the project's"
		}
		return path, ""
	}
	if j.Functions["command_not_found_handle"] || j.Functions["command_not_found_handler"] {
		return "", name + " is not there, and a function is called instead"
	}
	return "", "" // the shell says that there is none
}

var (
	isCount  = regexp.MustCompile(`^[-+]?[0-9]+(\.[0-9]+)?[A-Za-z]{0,3}$`)
	isLines  = regexp.MustCompile(`^([0-9]+|\$)(,([0-9]+|\$))?p(; ?([0-9]+|\$)(,([0-9]+|\$))?p)*;?$`)
	isFormat = regexp.MustCompile(`^([^%]|%%|%-?[0-9]*(\.[0-9]+)?[sbc])*$`)
)

// word says why w, a word of a command that runs in dir, has to be asked about.
func (j *judge) word(dir string, w word) string {
	ok := true
	switch w.kind {
	case aText:
	case aNumber:
		ok = isCount.MatchString(w.text)
	case aLines: // no command of sed's but p: w writes, e runs
		ok = isLines.MatchString(w.text)
	case aFormat: // zsh reckons for %d, and reckoning sets variables; %n sets one everywhere
		ok = isFormat.MatchString(w.text)
	case aDate: // anything else sets the clock
		ok = strings.HasPrefix(w.text, "+")
	case aGlob:
		if s := secretGlob(w.text); s != "" {
			return fmt.Sprintf("%s takes in %s", w.text, s)
		}
	default:
		if w.text == "-" {
			return "" // what comes in
		}
		return j.reach(dir, w.text, w.kind)
	}
	if !ok {
		return fmt.Sprintf("%q is more than is known", w.text)
	}
	return ""
}
