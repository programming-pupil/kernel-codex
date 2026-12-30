package patch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/diff"
)

// Plan is a patch worked out against the files as they are: what every
// one of them becomes. Making one only reads. If any part of the patch
// does not fit there is no Plan, and no file has changed: a patch is
// applied whole or not at all. (Codex's tool checks a patch the same way
// first, then applies it file by file, working each out again; its
// apply_patch command does not check at all.)
type Plan struct {
	changes []change
	notes   []string
	changed []Change // what Apply did (Lesson 57)
}

// change is what happens to one file.
type change struct {
	file   File
	write  *target     // where text goes; nil: nowhere (Delete)
	text   string      // the whole new file
	like   fs.FileInfo // the file it gets its permissions from; nil: none
	remove *target     // what goes: a Delete's file, a move's old one
	rename *target     // the new spelling of write's own name (README for readme)

	// Lesson 57: what was there before, for the diff.
	was  *diff.Version // the file the change is about
	over *diff.Version // the file a move replaces, if there is one
}

// target is a file a patch writes or removes, as it was when planned.
type target struct {
	name string      // as the model wrote it
	path string      // where it really is, links followed
	info fs.FileInfo // nil: there is no such file
}

// Plan works p out against the files, relative paths taken from dir. It
// tells everything that does not fit, not only the first: one answer is
// then enough to put it all right.
func (p *Patch) Plan(dir string) (*Plan, error) {
	pl := &Plan{}
	var errs []error
	for _, f := range p.Files {
		c, notes, err := planFile(dir, f)
		if err == nil {
			err = pl.clash(c)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		pl.changes, pl.notes = append(pl.changes, c), append(pl.notes, notes...)
	}
	if errs != nil {
		return nil, errors.Join(errs...)
	}
	return pl, nil
}

func planFile(dir string, f File) (change, []string, error) {
	c := change{file: f}
	fail := func(what, name string, err error) (change, []string, error) {
		return c, nil, fmt.Errorf("%s %s: %w", what, name, cause(err))
	}
	var err error
	switch f.Action {
	case Delete:
		if c.remove, err = locate(dir, f.Path, false); err == nil {
			err = c.remove.mustBe(anyFile)
		}
		if err != nil {
			return fail("Failed to delete file", f.Path, err)
		}
		c.was = version(c.remove)
		return c, nil, nil

	case Add:
		if c.write, err = locate(dir, f.Path, true); err == nil && c.write.info != nil {
			err = c.write.mustBe(regular)
		}
		if err != nil {
			return fail("Failed to add file", f.Path, err)
		}
		if err := ours(f.Path, strings.Split(f.Content, "\n"), nil); err != nil {
			return c, nil, err
		}
		c.text = f.Content
		if c.like = c.write.info; c.like != nil {
			c.was = version(c.write)
			return c, []string{f.Path + " was there before; its old contents are gone."}, nil
		}
		return c, nil, nil
	}

	// Update.
	if c.write, err = locate(dir, f.Path, true); err == nil {
		err = c.write.mustBe(regular)
	}
	var before []byte
	if err == nil {
		before, err = os.ReadFile(c.write.path)
	}
	if err == nil && !utf8.Valid(before) {
		err = errors.New("it is not UTF-8 text")
	}
	if err != nil {
		return fail("Failed to read file to update", f.Path, err)
	}
	c.like, c.was = c.write.info, diff.TextOf(string(before), c.write.info.Mode())
	after, notes, err := edit(f.Path, string(before), f.Chunks)
	if err != nil {
		return c, nil, err
	}
	if len(f.Chunks) == 0 {
		after = string(before) // only a new name: not even the last newline
	}
	c.text = after
	if f.MoveTo != "" {
		if err := c.moveTo(dir, f, &notes); err != nil {
			return fail("Failed to move "+f.Path+" to", f.MoveTo, err)
		}
	}
	return c, notes, nil
}

// moveTo has c write a new file and remove the old one, as mv does: if
// the new name is a link, the link is replaced, not what it points to.
//
// The new name may be the file itself. Codex writes the new file, then
// removes the old one: the file is gone, and the answer is "Success"
// (openai/codex issue 34210). It takes no odd patch for that, only
// readme.md becoming README.md on a disk that takes the two for one, as
// macOS's does.
func (c *change) moveTo(dir string, f File, notes *[]string) error {
	from, err := locate(dir, f.Path, false)
	if err != nil {
		return err
	}
	to, err := locate(dir, f.MoveTo, false)
	if err != nil {
		return err
	}
	switch {
	case to.path == from.path:
		return nil // it stays where it is
	case to.info == nil:
	case os.SameFile(from.info, to.info) && !linked(to.info):
		c.rename = to // one file, one name, spelled in two ways
		return nil
	case to.info.Mode()&fs.ModeSymlink != 0 && os.SameFile(c.write.info, follow(to)), os.SameFile(from.info, to.info):
		return errors.New("it is the same file, under another name")
	default:
		if err := to.mustBe(anyFile); err != nil {
			return err
		}
		*notes = append(*notes, f.MoveTo+" was there before; its old contents are gone.")
		c.over = version(to)
	}
	c.write, c.remove = to, from
	return nil
}

// clash says whether c touches a file that a change before it does.
// Every new file is worked out from the old one on disk, so the second of
// two changes to one file would undo the first.
func (pl *Plan) clash(c change) error {
	for _, a := range pl.changes {
		for _, x := range a.targets() {
			for _, y := range c.targets() {
				if x.path == y.path || x.info != nil && y.info != nil && os.SameFile(x.info, y.info) {
					as := ""
					if x.name != y.name {
						as = " (as " + x.name + " and as " + y.name + ")"
					}
					return fmt.Errorf("multiple operations target one file: %s%s. Put its changes under one header", y.name, as)
				}
			}
		}
	}
	return nil
}

func (c change) targets() []*target {
	return slices.DeleteFunc([]*target{c.write, c.remove, c.rename}, func(t *target) bool { return t == nil })
}

// Paths are the files applying the plan writes or removes, where they
// really are: a path in the patch may lead elsewhere through "..", or a
// link.
func (pl *Plan) Paths() []string {
	var paths []string
	for _, c := range pl.changes {
		for _, t := range c.targets() {
			paths = append(paths, t.path)
		}
	}
	return paths
}

// Summary is what the model reads once the plan is applied: Codex's words
// (print_summary), and the notes, which are kcodex's.
func (pl *Plan) Summary() string {
	var b strings.Builder
	b.WriteString("Success. Updated the following files:\n")
	for _, a := range []Action{Add, Update, Delete} {
		for _, c := range pl.changes {
			if c.file.Action == a {
				b.WriteString(c.String() + "\n")
			}
		}
	}
	for _, n := range pl.notes {
		b.WriteString("Note: " + n + "\n")
	}
	return b.String()
}

// String is c in a list of changes: "M main.go".
func (c change) String() string {
	name := c.file.Path
	if c.file.MoveTo != "" {
		name = c.file.MoveTo
	}
	return string(c.file.Action) + " " + name
}

// locate finds the file name stands for, from dir. With followLast, a name
// that is a link stands for what it points to; without, for the link.
// Links on the way to it are followed either way.
func locate(dir, name string, followLast bool) (*target, error) {
	path := filepath.Clean(name)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	stat := os.Lstat
	if followLast {
		stat = os.Stat
	}
	info, err := stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil && followLast {
		real, err := filepath.EvalSymlinks(path)
		return &target{name: name, path: real, info: info}, err
	}
	if err != nil {
		if _, err := os.Lstat(path); err == nil {
			return nil, errors.New("it is a link to a file that is not there")
		}
	}
	parent, err := realDir(filepath.Dir(path))
	return &target{name: name, path: filepath.Join(parent, filepath.Base(path)), info: info}, err
}

// Locate is where the file name really is, from dir, links followed, and
// what is there; nil: nothing. Lesson 57.
func Locate(dir, name string) (path string, info fs.FileInfo, err error) {
	t, err := locate(dir, name, true)
	if err != nil {
		return "", nil, err
	}
	return t.path, t.info, nil
}

// realDir is dir with the links in it followed, as far as it exists.
func realDir(dir string) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if up := filepath.Dir(dir); errors.Is(err, fs.ErrNotExist) && up != dir {
		real, err = realDir(up)
		return filepath.Join(real, filepath.Base(dir)), err
	}
	return real, err
}

// follow is what the link t points to; nil if nothing.
func follow(t *target) fs.FileInfo {
	info, _ := os.Stat(t.path)
	return info
}

const (
	regular = fs.ModeType                   // no bit of these: a file with contents
	anyFile = fs.ModeType &^ fs.ModeSymlink // or a link
)

// mustBe says what is wrong if t is not there, or is of one of the types.
// A named pipe would keep a read waiting for good; a directory is not for
// a patch to remove.
func (t *target) mustBe(not fs.FileMode) error {
	switch {
	case t.info == nil:
		return fs.ErrNotExist
	case t.info.IsDir():
		return errors.New("it is a directory")
	case t.info.Mode()&not != 0:
		return errors.New("it is not a regular file")
	}
	return nil
}

// cause is err without the path in front, which is not the one the model
// wrote.
func cause(err error) error {
	var p *fs.PathError
	var l *os.LinkError
	switch {
	case errors.As(err, &p):
		return p.Err
	case errors.As(err, &l):
		return l.Err
	}
	return err
}
