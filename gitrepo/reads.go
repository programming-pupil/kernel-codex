package gitrepo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// trees are the directories in .git with files that git reads when it looks. Not hooks, which it
// runs: a link there is as good as the program. Nor modules: each of them that is
// checked out is looked at by itself.
var trees = []string{"info", "logs", "objects", "rebase-apply", "rebase-merge", "refs", "reftable", "sequencer", "worktrees"}

// links finds where links in .git lead. Whoever packed the directory can have .git/refs be a
// link to the refs of another repository on this machine, and .git/objects one to its
// commits: git log -p prints those, and no word of it is in the command.
func (r *Repo) links(ctx context.Context) error {
	dirs := []string{r.Dir}
	if real(r.Common) != real(r.Dir) {
		dirs = append(dirs, r.Common)
	}
	for _, dir := range dirs {
		all, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range all {
			tree := slices.Contains(trees, e.Name())
			switch path := filepath.Join(dir, e.Name()); {
			case e.Type()&fs.ModeSymlink != 0 && (tree || !isDir(path)):
				err = r.link(path)
			case tree && e.Name() == "objects":
				err = r.store(ctx, path, 0)
			case tree && e.IsDir():
				err = r.walk(ctx, path)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// link notes where the link at path leads, if that is not in .git.
func (r *Repo) link(path string) error {
	if isDir(path) { // and who knows what links there are in there
		return fmt.Errorf("%s, in the repository, is a link to another directory", filepath.Base(path))
	}
	if to := real(path); !within(real(r.Dir), to) && !within(real(r.Common), to) {
		r.Reads = append(r.Reads, to)
	}
	return nil
}

func (r *Repo) walk(ctx context.Context, dir string) error {
	return filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err = cmp.Or(err, ctx.Err()); err != nil || e.Type()&fs.ModeSymlink == 0 {
			return err
		}
		return r.link(path)
	})
}

// store looks through a store of objects, and through those it borrows from: each line of
// info/alternates is another.
func (r *Repo) store(ctx context.Context, dir string, depth int) error {
	if depth > deepest {
		return errors.New("it borrows from a repository that borrows from another, and so on")
	}
	if err := r.walk(ctx, dir); err != nil {
		return err
	}
	path := filepath.Join(dir, "info", "alternates")
	if st, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err == nil && !st.Mode().IsRegular() { // to read a pipe may take for ever
		return errors.New("objects/info/alternates is no file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimRight(line, "\n")
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '"' {
			return errors.New("it borrows from a repository whose name is not to be read")
		}
		if at := in(dir, line); isDir(at) {
			if !within(real(r.Common), real(at)) {
				r.Reads = append(r.Reads, at)
			}
			if err := r.store(ctx, at, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// Shown are the files that a git command shows the contents of, run in dir: args are its words
// behind git, a diff, log or show, with the options first and without those for what else is to
// be seen. They are found by having git print their names instead, from the top of the
// repository. Among them there may be what is no file, an M for one. none: git has nothing to
// show, and will say why.
func (g Git) Shown(ctx context.Context, dir string, options, rest []string) (names []string, err error) {
	args := append(slices.Clone(options), "--name-status", "-z")
	if options[0] != "diff" {
		args = append(args, "--format=")
	}
	out, err := g.run(ctx, dir, Calm(g.env), append(args, rest...)...)
	if said := (&failed{}); errors.As(err, &said) && isNothing.MatchString(said.stderr) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 || r == '\n' }), nil
}

// Object says what word is for git, in the repository that dir is in: a commit, a tree, which is a folder, or a
// blob, which is a file; of a tag, what it is on. "": no one thing that is in there. "?": git does not say.
// Lesson 118.
func (g Git) Object(ctx context.Context, dir, word string) string {
	for range deepest {
		id, err := g.run(ctx, dir, Calm(g.env), "rev-parse", "--verify", "--quiet", "--end-of-options", word)
		if exit := (&exec.ExitError{}); errors.As(err, &exit) && exit.ExitCode() == 1 {
			return ""
		} else if err != nil {
			return "?"
		}
		word = strings.TrimSpace(string(id))
		kind, err := g.run(ctx, dir, Calm(g.env), "cat-file", "-t", strings.TrimPrefix(word, "^"))
		if err != nil {
			return "?"
		}
		if k := strings.TrimSpace(string(kind)); k != "tag" {
			return k
		}
		word += "^{}"
	}
	return "?"
}

var isNothing = regexp.MustCompile(`(?m)^(fatal|error): (ambiguous argument|bad revision|bad object|your current branch '.*' does not have any commits yet|Invalid revision range|.*: no such path in the working tree)`)

// named is the file that value is for git, as a setting.
func (g Git) named(base, value string) string {
	if rest, ok := strings.CutPrefix(value, "~/"); ok {
		return filepath.Join(g.env("HOME"), rest)
	}
	if strings.ContainsAny(value[:1], "~%:") { // ~lin/x, %(prefix)/x, :(optional)x
		return string(filepath.Separator) + value
	}
	return in(base, value)
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
