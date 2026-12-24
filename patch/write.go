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
	p, err := Parse(text)
	var pl *Plan
	if err == nil {
		pl, err = p.Plan(dir)
	}
	if err != nil {
		return "", nil, fmt.Errorf("apply_patch verification failed: %w\nNo files were changed", err)
	}
	if err := pl.Apply(ctx); err != nil {
		return "", pl.Changed(), err
	}
	return pl.Summary(), pl.Changed(), nil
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
	st := stage{new: make([]string, len(pl.changes))}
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
		err := c.commit(st.new[i])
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
	new  []string // each change's new file; "": none, or it is written in place
	dirs []string // the directories made for them
}

// clean removes what did not get to its place. What did is not there any
// more under the name it was made by, and a directory with a file in it
// stays.
func (st *stage) clean() {
	for _, path := range st.new {
		os.Remove(path)
	}
	for _, dir := range slices.Backward(st.dirs) {
		os.Remove(dir)
	}
}

// prepare writes c's new file next to its place, and returns its path. It
// is "" if the file has to be written in place, because a new one would
// not be the same to others: it has a second name (a hard link), or an
// owner a new file does not get; or because its directory takes no new
// files. Editors make the same choice (vim: backupcopy=auto).
func (st *stage) prepare(c change) (path string, err error) {
	dir, old := filepath.Dir(c.write.path), c.write.info
	replaces := old != nil && c.remove == nil // not a move onto a file, which it need not keep
	if replaces {
		// A rename asks for no permission of the file it replaces. The
		// one who made it read-only is asked here.
		f, err := os.OpenFile(c.write.path, os.O_WRONLY, 0)
		if err != nil {
			return "", err
		}
		f.Close()
		if linked(old) {
			return "", nil
		}
	} else if err := st.mkdir(dir); err != nil {
		return "", err
	}

	mode := fs.FileMode(0o666) // a new file: the user's umask takes off what it does
	if c.like != nil {
		mode = c.like.Mode().Perm()
	}
	path = filepath.Join(dir, ".kcodex-"+rand.Text())
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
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
		return "", os.Remove(path)
	}
	if err == nil {
		err = fill(f, c.text)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(path)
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
	if err := os.Mkdir(dir, 0o777); err != nil {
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
			return errors.New("the file was changed since the patch was worked out. Read it again")
		}
	}
	return nil
}

// rename is os.Rename; the tests make it fail.
var rename = os.Rename

// commit puts c in place, from its new file at path.
func (c change) commit(path string) error {
	if err := c.unmoved(); err != nil { // by a change before this one, too
		return err
	}
	if c.write != nil {
		inPlace := path == ""
		if !inPlace {
			err := rename(path, c.write.path)
			// EBUSY: something is mounted on the file, as containers do.
			inPlace = errors.Is(err, syscall.EBUSY) && c.write.info != nil
			if err != nil && !inPlace {
				return err
			}
		}
		if inPlace {
			if err := overwrite(c.write.path, c.text); err != nil {
				return err
			}
		}
	}
	if c.rename != nil {
		return rename(c.write.path, c.rename.path)
	}
	if c.remove != nil {
		return os.Remove(c.remove.path)
	}
	return nil
}

// overwrite writes text into the file itself.
func overwrite(path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(fill(f, text), f.Close()); err != nil {
		return fmt.Errorf("%w (the file may be cut short)", cause(err))
	}
	return nil
}
