package readonly

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Lesson 112: git. Every letter of "git status --short" is understood, and what it does is
// for the repository to say: who wrote its .git/config may have put a program there, which
// git starts. So the words are read as for any program, and then the repository is looked
// at (gitrepo), each time, for it may be another one by now.

// git says why a git command has to be asked about. put is what comes before git's own
// words; args[0] is git.
func (j *judge) git(args []string) string {
	words := []string{"git"}
	dirs := j.dirs
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--no-pager", a == "--no-optional-locks":
			continue
		case a == "-C" && i+1 < len(args) && args[i+1] != "":
			i++
			dirs = slices.Clone(dirs)
			for k := range dirs {
				dirs[k] = in(dirs[k], args[i])
			}
			continue
		case strings.HasPrefix(a, "-") && a != "--version": // -c sets a setting, --git-dir names a repository, --exec-path other programs
			return "git " + a + " is not known"
		default:
			words = append(words, args[i:]...)
		}
		break
	}
	prog, n := j.list.find(words)
	if prog == nil {
		if len(words) > 1 {
			return "git " + words[1] + NotListed
		}
		return "git" + NotListed
	}
	if why := j.gitEnv(); why != "" {
		return why
	}
	path, why := j.where("git")
	if why != "" {
		return why
	}
	rest, why := prog.read(words[n:])
	if why != "" {
		return strings.Join(words[:n], " ") + ": " + why
	}
	if words[len(words)-1] == "--version" {
		return ""
	}
	if path == "" {
		return "" // there is no git, and the shell says so
	}
	for _, dir := range dirs {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || !j.inside(real) {
			return "it runs in " + dir + ", outside the working directory"
		}
		repo, err := j.repo(path, real)
		if j.Door != nil {
			j.gitShuts(real, cmp.Or(repo.Top, real), rest)
			j.read = true
			if repo.Dir == "" && words[1] == "diff" { // then it is a diff of two files, or folders
				if why := j.trees("", real, nil, operands(rest)); why != "" {
					return why
				}
			}
			if j.outside(repo) != "" || err != nil || j.repository(repo) != "" { // it is asked about, and whoever is, is told
				j.mayShow(path, real, repo, err, prog, words[1:n], words[n:], rest)
			}
			j.told, j.found = "", nil
		}
		if why := j.outside(repo); why != "" {
			return why
		}
		if err != nil {
			j.told = "what this repository has git start is not to be found out"
			return "what the repository has git start is not to be found out: " + err.Error()
		}
		if why := j.repository(repo); why != "" {
			return why
		}
		if len(repo.Passwords) > 0 && words[1] == "remote" {
			j.told = "an address may have a password in it"
			return "an address may have a password in it: " + repo.Passwords[0]
		}
		for _, w := range rest {
			if why := j.gitWord(real, w, repo.Dir == ""); why != "" {
				return why
			}
		}
		if repo.Dir != "" {
			if why := j.shows(path, real, cmp.Or(repo.Top, real), prog, words[1:n], words[n:]); why != "" {
				return why
			}
			if why := j.byNumber(path, real, cmp.Or(repo.Top, real), words[1], rest); j.Door != nil && why != "" {
				return why
			}
		}
	}
	return ""
}

// mayShow notes what a git command that is asked about for another reason would show and is not to: git is asked,
// if it is safe to, and if not all there is counts.
func (j *judge) mayShow(git, dir string, repo gitrepo.Repo, err error, prog *program, sub, args []string, rest []word) {
	top := cmp.Or(repo.Top, dir)
	if err == nil && j.repository(repo) == "" {
		if j.shows(git, dir, top, prog, sub, args) == "" {
			j.byNumber(git, dir, top, sub[0], rest)
		}
		return
	}
	if h := j.Door.Inside(top); h != nil && slices.Contains(prints, sub[0]) {
		j.comesBy(Shut{Verdict: within(h, top)})
	}
}

// operands are what words are about.
func operands(words []word) (all []string) {
	for _, w := range words {
		if w.names() {
			all = append(all, w.text)
		}
	}
	return all
}

// repo is what gitrepo finds from dir, looked for once in a line.
func (j *judge) repo(git, dir string) (gitrepo.Repo, error) {
	if r, ok := j.repos[dir]; ok {
		return r, nil
	}
	if j.Git == nil {
		return gitrepo.Repo{}, fmt.Errorf("nobody looks")
	}
	r, err := j.Git(git, dir)
	if err == nil {
		if j.repos == nil {
			j.repos = map[string]gitrepo.Repo{}
		}
		j.repos[dir] = r
	}
	return r, err
}

// repository says why r has to be asked about, whatever git is to show of it.
func (j *judge) repository(r gitrepo.Repo) string {
	if len(r.Found) > 0 {
		j.found = r.Found
		return j.says(r.Found)
	}
	if r.Fetches != "" {
		j.told = "the repository is not all here, and git fetches what it misses"
		return "the repository is not all here: what git misses it fetches from " + r.Fetches
	}
	return ""
}

// shows says why what a git diff, log or show prints has to be asked about: there is a file in
// it whose name is one for secrets. In the words there is none: git diff is all that has
// changed, and git show HEAD~3 may be the commit that had an .env in it. So git is asked.
func (j *judge) shows(git, dir, top string, prog *program, sub, args []string) string {
	options, rest := prog.apart(args)
	always := sub[0] == "diff" || sub[0] == "show"
	has := func(names []string) bool {
		return slices.ContainsFunc(options, func(o option) bool {
			return slices.ContainsFunc(o.names, func(n string) bool { return slices.Contains(names, n) })
		})
	}
	if !slices.Contains([]string{"diff", "log", "show"}, sub[0]) || !has(patches) && (!always || has(instead)) {
		return ""
	}
	if sub[0] == "show" && len(rest) > 0 && !slices.ContainsFunc(rest, func(w string) bool { return !inCommit(dir, w) }) {
		return "" // files of a commit, by their names, which gitWord has looked at
	}
	if j.Shown == nil {
		return "what it shows is not to be found out"
	}
	ask := slices.Clone(sub)
	for _, o := range options {
		if !slices.Contains([]string{"--check", "--exit-code", "--quiet", "--graph", "--no-patch"}, o.words[0]) {
			ask = append(ask, o.words...)
		}
	}
	names, err := j.Shown(git, dir, ask, rest)
	if err != nil {
		j.told = "what it shows is not to be found out"
		return j.told + ": " + err.Error()
	}
	if why := j.reads(top, names, j.Door.AskName); why != "" { // Lesson 118: of a link git shows where it leads
		return why
	}
	for _, name := range names {
		if s := Secret(name); s != "" {
			j.told = "it shows a file whose name is one for secrets"
			return "it shows " + name + ": a name for secrets"
		}
	}
	return ""
}

// Options with which git prints what is in files, and with which it prints something else
// instead, if none of the others is there.
var (
	patches = []string{"-p", "-u", "-U", "-c", "-m", "--patch", "--unified", "--check", "--word-diff", "--color-words", "--function-context"}
	instead = []string{"-s", "--no-patch", "--quiet", "--stat", "--numstat", "--shortstat", "--summary", "--compact-summary", "--name-only", "--name-status", "--raw"}
)

// inCommit says whether w is a file in a commit, HEAD:a.go, and not a commit, nor what git
// takes for a pattern (:!vendor) or for a file here.
func inCommit(dir, w string) bool {
	commit, file, ok, _ := cut(w)
	if _, err := os.Lstat(in(dir, w)); err == nil || !ok {
		return false
	}
	return commit != "" || file != "" && !strings.ContainsAny(file[:1], "/!^(")
}

// cut cuts w, COMMIT:FILE, where git does: at the first colon that is in no braces. In
// HEAD^{/fix: a} and main@{10:00} there is none, and they are commits. Not sure: a brace
// that nothing closes or that not every git counts, or a FILE that is not all of the rest.
func cut(w string) (commit, file string, ok, sure bool) {
	deep, sure := 0, true
	for i, c := range w {
		switch {
		case c == '{' && i > 0 && strings.Contains("@^", w[i-1:i]):
			deep++
		case c == '{':
			sure = !strings.Contains(w, ":") // git before 2.49 counts it too
		case c == '}' && deep > 0:
			deep--
		case c == ':' && deep == 0:
			return w[:i], w[i+1:], true, sure && !isMore.MatchString(w[i+1:])
		}
	}
	return "", "", false, sure && deep == 0
}

// isMore is in what stands behind COMMIT: when git may take all of it together for
// something else, and for a commit most of all: HEAD:a..main, HEAD^{/a} b: c}, or what git
// describe says, v1:2-3-gc0ffee.
var isMore = regexp.MustCompile(`[{}]|\.\.([^/]|$)|-g[0-9A-Fa-f]+([~^].*)?$`)

// outside says what of r is not in the directories that may be read.
func (j *judge) outside(r gitrepo.Repo) string {
	if r.Dir == "" {
		return "" // there is none, and git says so
	}
	why := j.elsewhere(r)
	if strings.HasSuffix(why, "secrets") {
		j.told = "some of the repository is not to be read"
	} else if why != "" {
		j.told = "some of the repository is outside the working directory"
	}
	return why
}

func (j *judge) elsewhere(r gitrepo.Repo) string {
	if r.Top != "" && !j.inside(follows(r.Top)) {
		return "the repository is all of " + r.Top + ", outside the working directory"
	}
	// Of a linked worktree, and of a submodule, .git is a file with the name of a directory
	// elsewhere. It says so itself, and anybody can write one: that other directory has to
	// say the same.
	dir, common := follows(r.Dir), follows(r.Common)
	if !j.inside(dir) && !r.Linked() {
		return "the repository is in " + r.Dir + ", outside the working directory"
	}
	if !j.inside(common) && common != dir && filepath.Dir(filepath.Dir(dir)) != common {
		return "the repository is in " + r.Common + ", outside the working directory"
	}
	for _, path := range r.Reads {
		p, err := whereis.Of(path)
		real := p.Path
		if err != nil || !j.inside(real) {
			return "git reads " + cmp.Or(real, path) + " there, outside the working directory"
		}
		if s := Secret(filepath.Base(real)); s != "" {
			return "git reads " + real + " there: a name for secrets"
		}
	}
	return ""
}

// says is for the first of found; how many more there are, if any.
func (j *judge) says(found []gitrepo.Found) string {
	s := Says(found[0], j.Dir)
	if n := len(found) - 1; n > 0 {
		s += fmt.Sprintf(" (and %d more)", n)
	}
	return s
}

// Says is what f is, and where, for the user, who works in dir.
func Says(f gitrepo.Found, dir string) string {
	switch where := f.Where(dir); {
	case f.Key == gitrepo.Hook:
		return "git runs a hook when it has looked: " + where
	case f.Starts != "":
		return fmt.Sprintf("%s, in %s, has git start %s", short(f.Key), short(where), f.Starts)
	default:
		return fmt.Sprintf("nobody knows what %s, in %s, has git do", short(f.Key), short(where))
	}
}

// short is s, or its two ends: who wrote a name into a repository may have made it long, for
// what stands behind it not to be seen.
func short(s string) string {
	if r := []rune(s); len(r) > 50 {
		return string(r[:20]) + "…" + string(r[len(r)-29:])
	}
	return s
}

// Told is Why, for the model. Who wrote the settings of a repository wrote the names in
// there, and may have written them for a model to read: it gets none of it but the plain
// ones, and no value. What such a text can do is for Lesson 114.
func (p Part) Told() string {
	if p.told != "" {
		return p.told
	}
	if len(p.Found) == 0 {
		return p.Why
	}
	var keys []string
	for _, f := range p.Found {
		if k := f.Simple(); !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	if len(keys) > 3 {
		keys = append(keys[:3], "…")
	}
	return "what this repository has set may have git start a program: " + strings.Join(keys, ", ")
}

func follows(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

// gitEnv says what in the environment makes of git something else than its words say. Its
// variables are the user's own, and may have it start what they like: they set them. But
// these here are the only ones that leave it the repository that is looked at.
func (j *judge) gitEnv() string {
	for _, name := range j.Names {
		if strings.HasPrefix(name, "GIT_") && !isGitEnv.MatchString(name) {
			return name + " has git do something else"
		}
	}
	if v := j.Env("GIT_EXTERNAL_DIFF"); gitrepo.Wanders(v) {
		return "GIT_EXTERNAL_DIFF is another program in each directory"
	} else if name, _, _ := strings.Cut(strings.TrimLeft(v, " "), " "); name != "" && !strings.Contains(name, "/") {
		if _, why := j.where(name); why != "" {
			return "GIT_EXTERNAL_DIFF: " + why
		}
	}
	for _, name := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM"} {
		if v := j.Env(name); v != "" && !filepath.IsAbs(v) {
			return name + " is another file in each directory"
		}
	}
	return ""
}

var isGitEnv = regexp.MustCompile(`^GIT_(PAGER|EDITOR|SEQUENCE_EDITOR|MERGE_AUTOEDIT|(AUTHOR|COMMITTER)_(NAME|EMAIL|DATE)|ASKPASS|TERMINAL_PROMPT|SSH|SSH_COMMAND|SSH_VARIANT|` +
	`CONFIG_(GLOBAL|SYSTEM|NOSYSTEM|COUNT|PARAMETERS|KEY_[0-9]+|VALUE_[0-9]+)|OPTIONAL_LOCKS|NO_LAZY_FETCH|EXTERNAL_DIFF|CEILING_DIRECTORIES|DISCOVERY_ACROSS_FILESYSTEM|PS1_[A-Z]+|LFS_[A-Z_]+)$`)

// isSuffix is a pattern for paths that is no more than a suffix, in all of a directory: in
// git's patterns a * goes over the / too, so a*b may be anywhere.
var isSuffix = regexp.MustCompile(`^([^*?\[\]\\]*/)?(\*\*/)?\*(\.[A-Za-z0-9_-]+)+$`)

// gitWord says why w, a word of a git command that runs in dir, has to be asked about.
// files: there is no repository, and git diff compares two files then.
func (j *judge) gitWord(dir string, w word, files bool) string {
	if w.kind == aPretty && (strings.Contains(w.text, "%G") || strings.Contains(w.text, "signature")) {
		return "git starts gpg for " + w.text
	}
	if w.kind != aRev {
		return j.word(dir, w)
	}
	// It may be a commit, a file, a file in a commit (HEAD:a.md), or a pattern for files
	// (:(exclude)a.md, *.go): it has to be right for all of them.
	path := w.text
	if i := strings.IndexAny(path, "~^"); i > 0 && strings.Contains(path, "^") && !strings.ContainsAny(path[:i], `*?[\:`) { // and to zsh a pattern: shellsplit.Command.Pattern
		names, _ := filepath.Glob(in(dir, path[:i]) + "*")
		for _, name := range names {
			if why := j.reach(dir, name, aTree); why != "" {
				j.told = "to zsh it may be a pattern for a file that is not to be read"
				return why
			}
		}
	}
	before, after, ok, sure := cut(path)
	if ok && before == "" {
		for _, magic := range []string{"(exclude)", "!", "^"} {
			if strings.HasPrefix(after, magic) {
				return "" // it leaves out more
			}
		}
		after = strings.TrimPrefix(after, "/") // from the top; or the last commit that says it
		sure = sure && !strings.HasPrefix(after, "(")
	}
	if !sure {
		return fmt.Sprintf("%q is more than is known", path)
	}
	if ok {
		for p := range strings.SplitSeq(after, ":") { // :0:a.md too
			if s := Secret(p); s != "" {
				return s + ": a name for secrets"
			}
		}
		if before != "" {
			return ""
		}
		path = after
	}
	if strings.ContainsAny(path, `*?[\`) {
		if !isSuffix.MatchString(path) {
			return fmt.Sprintf("%q is more than is known", w.text)
		}
		last := path[strings.LastIndexByte(path, '/')+1:]
		s := secretGlob(last)
		if s == "" {
			s = Secret(strings.Replace(last, "*", "x", 1)) // *.pem: git leaves out none, with a dot in front or not
		}
		if s != "" {
			return fmt.Sprintf("%s takes in %s", w.text, s)
		}
		if path = path[:strings.IndexByte(path, '*')]; path == "" {
			return ""
		}
	}
	if files {
		return j.reach(dir, path, aFile)
	}
	return j.reach(dir, path, aTree)
}
