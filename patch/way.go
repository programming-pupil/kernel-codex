package patch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// Lesson 118: a patch goes through the door to each file, twice. As it is worked out: what is shut is not even
// read, for whether a line is in a file is something of what the file says. And as it is written: somebody
// may have been asked in between, for minutes, and a command that runs on may have turned a link around. So
// a file is written in the folder that was looked at, held open, and not by its path.

// Way is how a patch gets to the files. The zero Way: by their paths, and to all the program may write.
type Way struct {
	Door *door.Door
	// Agreed are files that somebody has agreed to have written, where the door alone does not let them be:
	// the paths of Plan.Paths. What is denied stays so.
	Agreed []string
}

// Plan works p out as Patch.Plan does. What is not to be written does not fit; what is, if somebody agrees to
// it, is in the plan's Beyond.
func (w Way) Plan(p *Patch, dir string) (*Plan, error) {
	pl := &Plan{way: w}
	var errs []error
	for _, f := range p.Files {
		c, notes, err := w.planFile(dir, f)
		if err == nil {
			err = pl.clash(c)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		pl.changes, pl.notes, pl.beyond = append(pl.changes, c), append(pl.notes, notes...), append(pl.beyond, c.beyond...)
	}
	if errs != nil {
		return nil, errors.Join(errs...)
	}
	return pl, nil
}

// Beyond are the files of the plan that may not be written unless somebody agrees to it, and why not.
func (pl *Plan) Beyond() []access.Verdict { return pl.beyond }

// Run is RunChanges by this way.
func (w Way) Run(ctx context.Context, dir, text string) (string, []Change, error) {
	p, err := Parse(text)
	var pl *Plan
	if err == nil {
		pl, err = w.Plan(p, dir)
	}
	if err == nil {
		for _, v := range pl.beyond {
			if !w.agreed(v) {
				err = errors.Join(err, v.Err())
			}
		}
	}
	if err != nil {
		return "", nil, fmt.Errorf("apply_patch verification failed: %w\nNo files were changed", err)
	}
	if err := pl.Apply(ctx); err != nil {
		return "", pl.Changed(), err
	}
	return pl.Summary(), pl.Changed(), nil
}

// may is an error if the plan is not to touch t, whoever agrees; and keeps in mind what somebody has to agree
// to. whole says that t is written into, and not only its name taken or given to another file.
func (w Way) may(c *change, t *target, whole bool) error {
	ask := w.Door.AskName
	if whole {
		ask = w.Door.Ask
	}
	v := ask(t.path, access.Write)
	switch {
	case v.OK:
		return nil
	case v.Final():
		return v.Err()
	}
	c.beyond = append(c.beyond, v)
	return nil
}

func (w Way) agreed(v access.Verdict) bool { return !v.Final() && slices.Contains(w.Agreed, v.Path) }

// read is the file at path.
func (w Way) read(path string) ([]byte, error) {
	f, err := w.Door.Open(path, func() (*os.File, error) { return os.Open(path) })
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// folder is where files are written: an *os.Root, or byPath.
type folder interface {
	OpenFile(name string, flag int, mode fs.FileMode) (*os.File, error)
	Lstat(name string) (fs.FileInfo, error)
	Mkdir(name string, mode fs.FileMode) error
	Rename(from, to string) error
	Remove(name string) error
	Close() error
}

// byPath is the folder at a path, whichever that is each time.
type byPath string

func (d byPath) OpenFile(name string, flag int, mode fs.FileMode) (*os.File, error) {
	return os.OpenFile(filepath.Join(string(d), name), flag, mode)
}
func (d byPath) Lstat(name string) (fs.FileInfo, error) {
	return os.Lstat(filepath.Join(string(d), name))
}
func (d byPath) Mkdir(name string, mode fs.FileMode) error {
	return os.Mkdir(filepath.Join(string(d), name), mode)
}
func (d byPath) Rename(from, to string) error {
	return rename(filepath.Join(string(d), from), filepath.Join(string(d), to))
}
func (d byPath) Remove(name string) error { return os.Remove(filepath.Join(string(d), name)) }
func (d byPath) Close() error             { return nil }

// in has do work in the folder that path is in, once that is held open and the file, called name there, may be
// written.
func (w Way) in(path string, do func(dir folder, name string) error) error {
	if w.Door == nil {
		return do(byPath(filepath.Dir(path)), filepath.Base(path))
	}
	root, v, err := w.Door.Folder(path)
	if err != nil {
		return err
	}
	defer root.Close()
	if !v.OK && !w.agreed(v) && !w.leadsTo(v) {
		return v.Err()
	}
	return do(root, filepath.Base(path))
}

// leadsTo says whether v is about a folder on the way to a file somebody agreed to, which has to be made for it.
func (w Way) leadsTo(v access.Verdict) bool {
	return !v.Final() && slices.ContainsFunc(w.Agreed, func(path string) bool { return strings.HasPrefix(path, v.Path+string(filepath.Separator)) })
}
