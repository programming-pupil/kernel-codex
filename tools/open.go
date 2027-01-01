package tools

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/access"
)

// Lesson 118: every file and folder that a tool opens for the model to read is opened here, and nowhere else
// in this package (TestOneWayIn). So there is one place that asks the turn's door about it, and a tool that is
// yet to be written cannot forget to.
//
// Who writes is package patch, and what a command opens nobody here sees.

// full is path as a call in turn means it, absolute: below root, if the tool keeps to one; else from the
// turn's directory. Nothing is taken out of it, for what a/link/../b is, is for the link to say.
func (t Turn) full(root *os.Root, path string) string {
	if root == nil {
		if filepath.IsAbs(path) {
			return path
		}
		return absolute(t.Cwd) + string(filepath.Separator) + path
	}
	return absolute(root.Name()) + string(filepath.Separator) + path
}

// open opens the file or the folder at path for the model to read. With a root, one that leaves it is
// refused, links and all; with or without, one that the turn's permissions shut.
func (t Turn) open(root *os.Root, path string) (*os.File, error) {
	if root == nil {
		path = t.full(nil, path)
		return t.Door.Open(path, func() (*os.File, error) { return os.Open(path) })
	}
	if filepath.IsAbs(path) {
		return root.Open(path) // which says that it leaves the root
	}
	return t.Door.Open(t.full(root, path), func() (*os.File, error) { return root.Open(path) })
}

// openOutput opens the saved output at path.
func (t Turn) openOutput(path string) (*os.File, error) {
	return t.Door.Open(path, func() (*os.File, error) { return t.Outputs.File(path) })
}

// stat is what is known of the file at path without opening it, if it may be read.
func (t Turn) stat(root *os.Root, path string) (fs.FileInfo, error) {
	if root != nil && filepath.IsAbs(path) {
		return root.Stat(path) // which says that it leaves the root
	}
	full := t.full(root, path)
	if err := t.Door.Ask(full, access.Read).Err(); err != nil {
		return nil, err
	}
	if root == nil {
		return os.Stat(full)
	}
	return root.Stat(path)
}

// inFolder has do work below dir, a folder of kcodex's own.
func inFolder(dir string, do func(*os.Root) error) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return do(root)
}

// unable is the error of a tool that could not do what with the file at path. What the permissions say of it
// stands for itself.
func unable(what, path string, err error) error {
	var no *access.Barred
	if errors.As(err, &no) {
		return no
	}
	return fmt.Errorf("unable to %s at `%s`: %w", what, path, reason(err))
}

// reason is err without the operation and the path package os put before
// it: the message has them.
func reason(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}
