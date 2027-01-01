// Package editfile changes a file the user has too: all of the new text is there, or all of
// the old, and never a part; its links stay links, and its mode stays. The config is written
// with it (Lesson 21), and the rules the user says yes to (Lesson 116).
package editfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// File is a file as Read found it: the one to write, at the end of its links, what it says,
// and its mode.
type File struct {
	Target, Text string
	Mode         fs.FileMode
}

// Read reads file to edit it. A file that is not there says nothing, and is to be made 0600,
// as one that says what only the user should read.
func Read(file string) (File, error) {
	target, ok := linkTarget(file)
	f := File{Target: target, Mode: 0o600}
	if !ok {
		return f, nil
	}
	b, err := os.ReadFile(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f, nil
	case err != nil:
		return f, err
	}
	f.Text = string(b)
	if fi, err := os.Stat(target); err == nil {
		f.Mode = fi.Mode().Perm()
	}
	return f, nil
}

// linkTarget follows file's links to the file at the end of them, there or
// not, and says it may be read. If they loop, or one cannot be read, it is
// file itself, which is not to be read: what it says is lost, and the
// file replaces the link.
func linkTarget(file string) (string, bool) {
	seen := map[string]bool{}
	cur := file
	for {
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return cur, true
		}
		if err != nil {
			return file, false
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return cur, true
		}
		if seen[cur] {
			return file, false
		}
		seen[cur] = true
		next, err := os.Readlink(cur)
		if err != nil {
			return file, false
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(cur), next)
		}
		cur = next
	}
}

// Write writes text to a new file next to f, then renames it to f.
func (f File) Write(text string) error {
	dir := filepath.Dir(f.Target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".edit-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing left there once renamed
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(f.Mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.Target)
}
