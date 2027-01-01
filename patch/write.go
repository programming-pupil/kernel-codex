package patch

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/programming-pupil/kernel-codex/access"
)

// Run reads a patch and applies it to the files, relative paths taken from
// dir. What it returns, the text or the error's, is for the model: both
// ways a patch comes in, the tool and the apply_patch command, are this
// call.
func Run(ctx context.Context, dir, text string) (string, error) {
	out, _, err := RunChanges(ctx, dir, text)
	return out, err
}

// RunChanges is Run, telling too what it changed on disk: with an error,
// what was changed before it. Lesson 57.
func RunChanges(ctx context.Context, dir, text string) (string, []Change, error) {
	return Way{}.Run(ctx, dir, text)
}

// Partial is the error of a plan that was stopped by a failure half way:
// some files are changed, and stay so.
type Partial struct {
	Done, Left []string // "M main.go"; Left starts with the one that failed
	Err        error
}

func (e *Partial) Error() string {
	return fmt.Sprintf("%v\nThe patch is applied in part. Changed:\n%s\nNot changed:\n%s",
		e.Err, strings.Join(e.Done, "\n"), strings.Join(e.Left, "\n"))
}

func (e *Partial) Unwrap() error { return e.Err }

// Apply writes what the plan says, in two steps. First every new file is
// written in full, next to the one it will replace, under a name of its
// own: that is where a full disk or a missing permission shows, and
// nothing has changed yet. Then each takes its place, which is one rename.
// Whoever opens a file, whenever, finds the old one or the new one: never
// half of one, not even after a power cut. Codex writes into the file
// itself, which empties it first (openai/codex issue 68417).
//
// If ctx ends before the second step, nothing changes; once that has
// started it is finished, being over in no time.
func (pl *Plan) Apply(ctx context.Context) error {
	st := stage{way: pl.way, new: make([]string, len(pl.changes))}
	for _, c := range pl.changes {
		path := ""
		if c.write != nil {
			path = c.write.path
		}
		st.at = append(st.at, path)
	}
	defer st.clean()
	for i, c := range pl.changes {
		err := ctx.Err()
		if err == nil && c.write != nil {
			st.new[i], err = st.prepare(c)
		}
		if err != nil {
			return fmt.Errorf("%w\nNo files were changed", c.failed(err))
		}
	}
	for _, c := range pl.changes {
		if err := c.unmoved(); err != nil {
			return fmt.Errorf("%w\nNo files were changed", c.failed(err))
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w\nNo files were changed", err)
	}
	for i, c := range pl.changes {
		err := c.commit(pl.way, st.new[i])
		pl.changed = append(pl.changed, c.changed(err == nil)...) // Lesson 57
		if err != nil {
			err = c.failed(err)
			if i == 0 {
				return err
			}
			e := &Partial{Err: err}
			for j, c := range pl.changes {
				if j < i {
					e.Done = append(e.Done, c.String())
				} else {
					e.Left = append(e.Left, c.String())
				}
			}
			return e
		}
	}
	return nil
}

func (c change) failed(err error) error {
	what := "Failed to write file " + c.file.Path
	if c.file.Action == Delete {
		what = "Failed to delete file " + c.file.Path
	} else if to := c.file.MoveTo; to != "" {
		what = "Failed to move " + c.file.Path + " to " + to
	}
	return fmt.Errorf("%s: %w", what, cause(err))
}

// stage is what Apply has put on disk that is not in its place yet.
type stage struct {
	way  Way
	at   []string // the file each change writes
	new  []string // each change's new file, by its name in the same folder; "": none, or it is written in place
	dirs []string // the directories made for them
}

// clean removes what did not get to its place. What did is not there any
// more under the name it was made by, and a directory with a file in it
// stays.
func (st *stage) clean() {
	for i, name := range st.new {
		if name != "" {
			_ = st.way.in(st.at[i], func(dir folder, _ string) error { return dir.Remove(name) })
		}
	}
	for _, path := range slices.Backward(st.dirs) {
		_ = st.way.in(path, func(dir folder, name string) error { return dir.Remove(name) })
	}
}

// prepare writes c's new file next to its place, and returns its name there. It
// is "" if the file has to be written in place, because a new one would
// not be the same to others: it has a second name (a hard link), or an
// owner a new file does not get; or because its directory takes no new
// files. Editors make the same choice (vim: backupcopy=auto).
func (st *stage) prepare(c change) (name string, err error) {
	if c.write.info == nil || c.remove != nil { // not a move onto a file, which it need not keep
		if err := st.mkdir(filepath.Dir(c.write.path)); err != nil {
			return "", err
		}
	}
	err = st.way.in(c.write.path, func(dir folder, old string) (err error) {
		name, err = prepareIn(dir, old, c)
		return err
	})
	return name, err
}

func prepareIn(dir folder, name string, c change) (path string, err error) {
	old := c.write.info
	replaces := old != nil && c.remove == nil
	if replaces {
		// A rename asks for no permission of the file it replaces. The
		// one who made it read-only is asked here.
		f, err := dir.OpenFile(name, os.O_WRONLY, 0)
		if err != nil {
			return "", err
		}
		f.Close()
		if linked(old) {
			return "", nil
		}
	}

	mode := fs.FileMode(0o666) // a new file: the user's umask takes off what it does
	if c.like != nil {
		mode = c.like.Mode().Perm()
	}
	path = ".kcodex-" + rand.Text()
	f, err := dir.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if replaces && errors.Is(err, fs.ErrPermission) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	info, err := f.Stat()
	if err == nil && c.like != nil {
		err = f.Chmod(mode) // what the umask took
	}
	if err == nil && replaces && !sameOwner(old, info) {
		f.Close()
		return "", dir.Remove(path)
	}
	if err == nil {
		err = fill(f, c.text)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = dir.Remove(path)
		return "", err
	}
	return path, nil
}

// fill writes text to f and has it on the disk, not only in memory: a
// rename that got there before the contents would, after a power cut,
// leave an empty file.
func fill(f *os.File, text string) error {
	if _, err := io.WriteString(f, text); err != nil {
		return err
	}
	return f.Sync()
}

// mkdir makes dir and the ones above it that are missing.
func (st *stage) mkdir(dir string) error {
	if _, err := os.Stat(dir); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := st.mkdir(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := st.way.in(dir, func(up folder, name string) error { return up.Mkdir(name, 0o777) }); err != nil {
		return err
	}
	st.dirs = append(st.dirs, dir)
	return nil
}

// unmoved says whether the files c is about are still what they were when
// the plan was made: another program, or the user, may have written them
// since, and would lose what they wrote.
func (c change) unmoved() error {
	for _, t := range c.targets() {
		now, err := os.Lstat(t.path)
		switch {
		case t.info == nil && errors.Is(err, fs.ErrNotExist):
		case t.info == nil && err == nil:
			return errors.New("there is a file by now")
		case err != nil:
			return err
		case !os.SameFile(now, t.info) || now.Size() != t.info.Size() || !now.ModTime().Equal(t.info.ModTime()):
			return errMoved
		}
	}
	return nil
}

var errMoved = errors.New("the file was changed since the patch was worked out. Read it again")

// rename is os.Rename; the tests make it fail.
var rename = os.Rename

// commit puts c in place, from its new file, called name next to it.
func (c change) commit(w Way, name string) error {
	if err := c.unmoved(); err != nil { // by a change before this one, too
		return err
	}
	if c.write != nil {
		if err := w.in(c.write.path, func(dir folder, old string) error { return c.put(w, dir, name, old) }); err != nil {
			return err
		}
	}
	if c.rename != nil {
		return w.in(c.rename.path, func(dir folder, to string) error { return dir.Rename(filepath.Base(c.write.path), to) })
	}
	if c.remove != nil {
		return w.in(c.remove.path, func(dir folder, name string) error { return dir.Remove(name) })
	}
	return nil
}

// put gives the new file, called name in dir, the name of the old one; or, if name is "", writes into that.
func (c change) put(w Way, dir folder, name, old string) error {
	inPlace := name == ""
	if !inPlace {
		err := dir.Rename(name, old)
		// EBUSY: something is mounted on the file, as containers do.
		inPlace = errors.Is(err, syscall.EBUSY) && c.write.info != nil
		if err != nil && !inPlace {
			return err
		}
	}
	if inPlace {
		return c.overwrite(w, dir, old)
	}
	return nil
}

// overwrite writes c's text into the file itself, called name in dir, once it is open and known to be the one
// the patch was worked out for: it is emptied only then. Lesson 118.
func (c change) overwrite(w Way, dir folder, name string) error {
	f, err := dir.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	now, err := f.Stat()
	if err == nil && !os.SameFile(now, c.write.info) {
		err = errMoved
	}
	if err == nil && w.Door != nil && linked(now) { // it may have got its second name since
		if v := w.Door.Ask(c.write.path, access.Write); !v.OK && !w.agreed(v) {
			err = v.Err()
		}
	}
	if err == nil {
		err = f.Truncate(0)
	}
	if err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(fill(f, c.text), f.Close()); err != nil {
		return fmt.Errorf("%w (the file may be cut short)", cause(err))
	}
	return nil
}
