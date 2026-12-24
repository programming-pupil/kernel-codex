//go:build unix

package patch

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func needsUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write anything")
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o777) }) // or it cannot be removed
}

// A new file cannot be made where the second change goes: the first, whose
// new file is ready by then, is not done, and its directories are gone.
func TestPrepareFails(t *testing.T) {
	needsUser(t)
	before := map[string]string{"a": "one\n", "ro/": "", "ro/x": ""}
	dir := files(t, map[string]string{"a": "one\n", "ro/x": ""})
	chmod(t, filepath.Join(dir, "ro"), 0o555)
	check(t, dir, text("*** Update File: a", "@@", "-one", "+ONE", "*** Add File: new/dir/b", "+b", "*** Add File: ro/c", "+c"),
		"Failed to write file ro/c: permission denied\nNo files were changed", before)
}

// A rename would replace a read-only file without asking.
func TestReadOnlyFile(t *testing.T) {
	needsUser(t)
	dir := files(t, map[string]string{"a": "one\n"})
	chmod(t, filepath.Join(dir, "a"), 0o444)
	check(t, dir, text("*** Update File: a", "@@", "-one", "+ONE"),
		"Failed to write file a: permission denied\nNo files were changed", map[string]string{"a": "one\n"})
}

// Files that must stay the ones they are, not be replaced by new ones, are
// written in place.
func TestInPlace(t *testing.T) {
	patch := text("*** Update File: d/a", "@@", "-one", "+ONE")
	for _, tt := range []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"a second name", func(t *testing.T, dir string) {
			if err := os.Link(filepath.Join(dir, "d/a"), filepath.Join(dir, "b")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory that takes no new files", func(t *testing.T, dir string) {
			needsUser(t)
			chmod(t, filepath.Join(dir, "d"), 0o555)
		}},
		{"a file something is mounted on", func(t *testing.T, dir string) { failRename(t, 1, syscall.EBUSY) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := files(t, map[string]string{"d/a": "one\ntwo\n"})
			tt.setup(t, dir)
			before, err := os.Stat(filepath.Join(dir, "d/a"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := run(t, dir, patch); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(filepath.Join(dir, "d/a"))
			if err != nil || !os.SameFile(before, after) {
				t.Errorf("another file took the place of d/a (%v)", err)
			}
			for name, contents := range tree(t, dir) {
				if name != "d/" && contents != "ONE\ntwo\n" || strings.Contains(name, ".kcodex-") {
					t.Errorf("%s: %q", name, contents)
				}
			}
		})
	}
}

// Whoever has the file open keeps the old one, whole: the new one takes its
// name, not its place on disk.
func TestReaderKeepsTheOldFile(t *testing.T) {
	dir := files(t, map[string]string{"a": "one\ntwo\n"})
	f, err := os.Open(filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := run(t, dir, text("*** Update File: a", "@@", "-one", "-two")); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "one\ntwo\n" {
		t.Errorf("the reader got %q, %v", data, err)
	}
	if got, want := tree(t, dir), map[string]string{"a": ""}; !maps.Equal(got, want) {
		t.Errorf("files after: %q, want %q", got, want)
	}
}

// Reading a named pipe nobody writes to never ends.
func TestPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o666); err != nil {
		t.Skip(err)
	}
	_, err := run(t, dir, text("*** Update File: pipe", "@@", "-a", "+b"))
	if want := "Failed to read file to update pipe: it is not a regular file"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v, want %s", err, want)
	}
}
