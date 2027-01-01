// Package gitrepo asks git what it will meet in a repository, before git is run there
// (Lesson 112).
//
// git status is two words, and there is nothing to be found in them. But it does what
// the repository says: a line in .git/config names a program that is to tell it which
// files have changed, and git starts that; a file with the right name in .git/hooks runs
// once it has looked. None of that comes with a clone. It is there if somebody else
// packed the directory, or if a program, or the model, has written it since.
//
// So of a repository the question is not what the command says, but who wrote what git
// goes by. What is in the user's own ~/.gitconfig they chose: their git-lfs may run. What is
// in the repository's, somebody gave them. git knows the two apart (git config
// --show-scope), and follows what the one includes, so git is asked, and its files are
// not read here.
//
// Of the repository's settings only those are let pass that are known to start nothing
// when git looks (known.go). A list of those that do would have to be complete: git 2.54
// has hooks in its settings, and 2.50 had none.
package gitrepo

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Git is the git that a command will find, and the environment it will have there.
type Git struct {
	Path string // absolute
	Env  []string
	// Roots are directories where others write too, the model for one: what is set in a file in
	// there counts as the repository's, though the user has it among their own.
	Roots []string
}

// Repo is what git finds from a directory. The zero Repo: there is none.
type Repo struct {
	Top    string // where its files are; "": it has none
	Dir    string // its .git, or for a linked worktree, or a submodule, where that says it is
	Common string // where its settings are and its hooks: Dir, but for a linked worktree
	// Found are what has git start a program, and settings of which nobody knows what
	// they have it do, its submodules' too. None: git looks, and that is all.
	Found []Found
	// Fetches is the remote that what is missing here is fetched from, as it is looked
	// at; "": nothing is missing. (git clone --filter)
	Fetches string
	// Passwords are the settings that are an address with a password in it.
	Passwords []string
	// Reads are the places that git reads here besides Top, Dir and Common: where a link in
	// .git leads (.git/refs may be somebody else's), the store of another repository that this
	// one borrows from (git clone --shared), the .git of a submodule, if it is not in this one,
	// and a file that a setting names. Absolute. Its submodules' too.
	Reads []string

	hooks bool // it says itself where its hooks are
}

// Found is one thing in a repository that decides what else runs.
type Found struct {
	File string `json:"file"`           // where it is written, absolute; of a hook, the hook
	Line int    `json:"line,omitempty"` // where in it; 0: that is not known
	Key  string `json:"key"`            // core.fsmonitor; hook, if it is one
	// Starts is what git starts for it, for its shell, in Dir. "": what it does is not known,
	// and its value is not told: it may be a password.
	Starts string `json:"starts,omitempty"`
	Dir    string `json:"dir,omitempty"`
}

// Hook is the one hook that git calls when it has only looked: it notes in its index what it
// has seen, and says so. It is the Key of such a Found.
const Hook = "post-index-change"

// Where is File and the line, as somebody in dir would write it.
func (f Found) Where(dir string) string {
	file := f.File
	for _, from := range []string{dir, real(dir)} { // git writes where a file is with no link in it
		if rel, err := filepath.Rel(from, f.File); err == nil && filepath.IsLocal(rel) {
			file = rel
		}
	}
	if f.Line == 0 {
		return file
	}
	return fmt.Sprintf("line %d of %s", f.Line, file)
}

// Look asks git about the repository that it finds from dir. It starts git a few times;
// these look too, and what they could be made to start is turned off (Calm). An error:
// nobody knows.
func (g Git) Look(ctx context.Context, dir string) (Repo, error) { return g.look(ctx, dir, "", 0) }

// deepest is how many submodules in one another are looked at, and widest how many of one
// repository.
const deepest, widest = 5, 50

// ErrTooMany: there are more submodules than are looked at.
var ErrTooMany = errors.New("it has more submodules than kcodex looks at")

// look is Look; up is the Dir of the repository that dir is a submodule of.
func (g Git) look(ctx context.Context, dir, up string, depth int) (Repo, error) {
	var r Repo
	if depth > deepest {
		return r, ErrTooMany
	}
	where := []string{"rev-parse", "--absolute-git-dir", "--git-common-dir", "--git-path", "hooks/" + Hook, "--show-toplevel"}
	// Without Calm, that says where no hooks are. To find a directory git starts nothing.
	out, err := g.run(ctx, dir, nil, where...)
	if said := (&failed{}); errors.As(err, &said) {
		switch {
		case strings.Contains(said.stderr, "not a git repository (or any "):
			return r, nil
		case strings.Contains(said.stderr, "must be run in a work tree"): // a bare one
			out, err = g.run(ctx, dir, nil, where[:len(where)-1]...)
			out = append(out, '\n')
		}
	}
	if err != nil {
		return r, err
	}
	at := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(at) != 4 {
		return r, errors.New("git does not name four places: is there a line end in a name?")
	}
	r.Dir, r.Common, r.Top = at[0], in(dir, at[1]), at[3]
	if r.Dir == up {
		return r, nil // the .git in dir is none, and git goes on up; for a submodule it does not
	}
	if err := g.settings(ctx, dir, &r); err != nil {
		return r, err
	}
	if err := r.links(ctx); err != nil {
		return r, err
	}
	r.hook(in(dir, at[2]))
	if r.Top == "" {
		return r, nil
	}
	return r, g.submodules(ctx, &r, depth)
}

// settings looks through what git goes by, from wherever it has it.
func (g Git) settings(ctx context.Context, dir string, r *Repo) error {
	out, err := g.run(ctx, dir, Calm(g.env), "config", "--list", "--includes", "--show-scope", "--show-origin", "--null")
	if err != nil {
		return err
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(out) > 0 && len(fields)%3 != 0 {
		return errors.New("git does not say who wrote its settings")
	}
	nth, calm := map[string]int{}, 0
	base := cmp.Or(r.Top, r.Dir) // git is there when it reads them, and writes their names from there
	for s := range slices.Chunk(fields, 3) {
		if len(s) < 3 {
			break // no settings at all
		}
		scope, origin := s[0], s[1]
		key, value, has := strings.Cut(s[2], "\n")
		if password(key, value) {
			r.Passwords = append(r.Passwords, key)
		}
		k, file := parse(key), strings.TrimPrefix(origin, "file:")
		if scope == "command" && (s[2] == "core.fsmonitor\nfalse" || s[2] == "core.hookspath\n"+os.DevNull) {
			calm++
		}
		if scope == "system" || scope == "global" || scope == "command" {
			// The user's own, or their machine's: that they have started everywhere. But scripts/x is
			// another program in each repository.
			if wanders := k.starts() && (Wanders(value) || g.planted(base, value)); !wanders && !g.shared(file) {
				continue
			}
		}
		if k.section == "remote" && k.name == "promisor" && isTrue(value, has) {
			r.Fetches = k.sub
		} else if k.section == "extensions" && k.name == "partialclone" {
			r.Fetches = value
		}
		r.hooks = r.hooks || key == "core.hookspath"
		if k.names() && value != "" {
			r.Reads = append(r.Reads, g.named(base, value))
		}
		nth[origin+"\x00"+key]++
		if k.known(value, has) {
			continue
		}
		f := Found{File: in(base, file), Key: key, Dir: base}
		f.Line = line(f.File, k, nth[origin+"\x00"+key])
		if k.starts() {
			f.Starts = value
		}
		r.Found = append(r.Found, f)
	}
	if calm != 2 { // git before 2.31
		return errors.New("this git does not take settings from its environment")
	}
	return nil
}

// shared says whether file, where the user has settings of their own, is in one of Roots.
func (g Git) shared(file string) bool {
	return filepath.IsAbs(file) && slices.ContainsFunc(g.Roots, func(dir string) bool { return within(real(dir), real(file)) })
}

// Wanders says whether command, which a user has for every repository, starts another program in
// each: scripts/x.
func Wanders(command string) bool { return isRelative.MatchString(command) }

var isRelative = regexp.MustCompile(`^["' \t]*(\.|[^/"' \t$~]+/)`)

// planted says whether the program of command, a name only, is found in one of Roots: PATH
// may have a directory of the project's in front, and there somebody else's git-lfs.
func (g Git) planted(base, command string) bool {
	m := isName.FindStringSubmatch(command)
	if m == nil {
		return false
	}
	for _, dir := range filepath.SplitList(g.env("PATH")) {
		path := filepath.Join(in(base, dir), m[1])
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return slices.ContainsFunc(g.Roots, func(root string) bool { return within(real(root), real(path)) || within(root, path) })
		}
	}
	return false
}

var isName = regexp.MustCompile(`^["' \t]*([^/"' \t$~]+)`)

// hook notes the hook at path, if it is there, git would run it, and it is the
// repository's: because that names the directory, wherever it is, or because it is in there.
// The user's own core.hooksPath may be a name like .githooks, and then a hook comes with a
// clone.
func (r *Repo) hook(path string) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return
	}
	here := func(dir string) bool { return dir != "" && (within(dir, path) || within(real(dir), real(path))) }
	if r.hooks || slices.ContainsFunc([]string{r.Top, r.Dir, r.Common}, here) {
		r.Found = append(r.Found, Found{File: path, Key: Hook, Starts: quoted(path), Dir: cmp.Or(r.Top, r.Dir)})
	}
}

// submodules looks at those that are checked out: git status and git diff run git in each,
// and that goes by the settings there. They are found in the index, and not in .gitmodules,
// which need not know of one.
func (g Git) submodules(ctx context.Context, r *Repo, depth int) error {
	out, err := g.run(ctx, r.Top, Calm(g.env), "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	n := 0
	for entry := range bytes.SplitSeq(out, []byte{0}) {
		if !bytes.HasPrefix(entry, []byte("160000 ")) {
			continue
		}
		_, path, _ := bytes.Cut(entry, []byte("\t"))
		sub := filepath.Join(r.Top, string(path))
		if _, err := os.Lstat(filepath.Join(sub, ".git")); err != nil {
			continue // not checked out
		}
		if n++; n > widest {
			return ErrTooMany
		}
		s, err := g.look(ctx, sub, r.Dir, depth+1)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for _, at := range []string{s.Top, s.Dir, s.Common} {
			if at != "" && !within(real(r.Common), real(at)) && !within(real(r.Top), real(at)) {
				s.Reads = append(s.Reads, at)
			}
		}
		r.Found, r.Reads = append(r.Found, s.Found...), append(r.Reads, s.Reads...)
		if r.Fetches == "" {
			r.Fetches = s.Fetches
		}
	}
	return nil
}

// Linked says whether the other side, where the settings are, names Top for its own: Dir
// does so for a linked worktree, in the file gitdir, and for a submodule, in core.worktree,
// which is where git has Top from, then. A file .git with the name of somebody else's
// repository in it has no such answer.
func (r Repo) Linked() bool {
	if r.Top == "" {
		return false
	}
	if b, err := os.ReadFile(filepath.Join(r.Dir, "gitdir")); err == nil {
		return real(in(r.Dir, strings.TrimSpace(string(b)))) == real(filepath.Join(r.Top, ".git"))
	}
	return line(filepath.Join(r.Dir, "config"), key{section: "core", name: "worktree"}, 1) > 0
}

// failed is a git that did not end well.
type failed struct {
	args   []string
	stderr string
	err    error
}

func (f *failed) Error() string {
	said, _, _ := strings.Cut(strings.TrimSpace(f.stderr), "\n")
	if said == "" {
		said = f.err.Error()
	}
	return "git " + f.args[0] + ": " + said
}

func (f *failed) Unwrap() error { return f.err }

// run runs git, with more in its environment, and has what it prints.
func (g Git) run(ctx context.Context, dir string, more []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, g.Path, args...)
	cmd.Dir = dir
	cmd.Env = slices.Concat(g.Env, more, []string{"LC_ALL=C", "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0"})
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return out.Bytes(), &failed{args, said.String(), err}
	}
	return out.Bytes(), nil
}

// env is the variable name of g's environment; of two, the last one counts.
func (g Git) env(name string) string {
	for _, v := range slices.Backward(g.Env) {
		if value, ok := strings.CutPrefix(v, name+"="); ok {
			return value
		}
	}
	return ""
}

// Calm is what a git that only looks gets in its environment besides env. It is the second
// lock on the door: between a look at a repository and the command, somebody may write in
// it. But for the last, none of it changes what git prints, and that is why no more is turned
// off: with the filters blank, each file that git-lfs keeps reads as changed.
//
//   - no note in the index of what was seen (git diff makes one all the same), and no
//     lock that the user's own git may run into;
//   - no fetch of what is missing;
//   - no fsmonitor, not even git's own, which would stay behind: it is there for speed;
//   - no hook from a file, nor, in a git that knows that, from the settings;
//   - a submodule at another commit is two numbers. The user may have git show what is new
//     in there (diff.submodule = diff): git log -p starts a git diff then in each directory
//     that an old commit had as a submodule. No index knows of those, and so nobody has
//     looked at what is set there.
//
// Settings in the environment are numbered: these come behind those of env. They reach the
// git that git runs in a submodule, as -c does.
func Calm(env func(string) string) []string {
	n, _ := strconv.Atoi(env("GIT_CONFIG_COUNT"))
	n = max(n, 0)
	calm := []string{"GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1"}
	for _, s := range [][2]string{
		{"core.fsmonitor", "false"}, {"core.hooksPath", os.DevNull},
		{"hook." + Hook + ".enabled", "false"}, {"diff.submodule", "short"},
	} {
		calm = append(calm, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, s[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, s[1]))
		n++
	}
	return append(calm, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n))
}

func in(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// real is path with its links followed, if it is there.
func real(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// quoted is path as one word for a shell.
func quoted(path string) string { return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'" }
