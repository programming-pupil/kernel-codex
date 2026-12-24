//go:build unix

package patch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/programming-pupil/kernel-codex/diff"
)

// Lesson 57: what a patch says it changed.

// changes runs a patch and lists what it says it changed, a line each:
// "path: before -> after", "-" for no file.
func changes(t *testing.T, dir, patch string) []string {
	t.Helper()
	_, list, err := RunChanges(t.Context(), dir, patch)
	if err != nil {
		t.Log(err)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := func(path string) string {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatal(err)
		}
		return rel
	}
	version := func(v *diff.Version) string {
		switch {
		case v == nil:
			return "-"
		case v.Mode&os.ModeSymlink != 0:
			return "link to " + v.Text
		case v.Binary:
			return "binary"
		case v.Mode.Perm() == 0:
			return fmt.Sprintf("%q with no mode", v.Text)
		}
		return fmt.Sprintf("%q", v.Text)
	}
	var out []string
	for _, c := range list {
		line := fmt.Sprintf("%s: %s -> %s", name(c.Path), version(c.Was), version(c.Is))
		if c.From != "" {
			line += ", from " + name(c.From)
		}
		out = append(out, line)
	}
	return out
}

func TestChanged(t *testing.T) {
	link := func(t *testing.T, dir string) { symlink(t, "a", filepath.Join(dir, "link")) }
	for _, tt := range []struct {
		name  string
		setup func(t *testing.T, dir string)
		patch string
		want  []string
	}{
		{"update", nil, text("*** Update File: a", "@@", "-one", "+ONE"), []string{`a: "one\n" -> "ONE\n"`}},
		{"add", nil, text("*** Add File: new/c", "+c"), []string{`new/c: - -> "c\n"`}},
		{"add over a file", nil, text("*** Add File: b", "+B"), []string{`b: "two\n" -> "B\n"`}},
		{"delete", nil, text("*** Delete File: a"), []string{`a: "one\n" -> -`}},
		{"move", nil, text("*** Update File: a", "*** Move to: c", "@@", "-one", "+ONE"),
			[]string{`c: - -> "ONE\n", from a`, `a: "one\n" -> -`}},
		{"move onto a file", nil, text("*** Update File: a", "*** Move to: b", "@@", "-one", "+ONE"),
			[]string{`b: "two\n" -> "ONE\n", from a`, `a: "one\n" -> -`}},
		{"in the order it was done", nil, text("*** Delete File: b", "*** Update File: a", "@@", "-one", "+ONE", "*** Add File: c", "+c"),
			[]string{`b: "two\n" -> -`, `a: "one\n" -> "ONE\n"`, `c: - -> "c\n"`}},

		// What a link points at is what changes; what goes is the link.
		{"update through a link", link, text("*** Update File: link", "@@", "-one", "+ONE"), []string{`a: "one\n" -> "ONE\n"`}},
		{"delete a link", link, text("*** Delete File: link"), []string{`link: link to a -> -`}},

		// What was there cannot be shown, but it was there.
		{"delete a binary", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "a"), []byte("a\x00b"), 0o666); err != nil {
				t.Fatal(err)
			}
		}, text("*** Delete File: a"), []string{`a: binary -> -`}},

		{"nothing: the second change cannot be worked out", nil,
			text("*** Update File: a", "@@", "-one", "+ONE", "*** Update File: b", "@@", "-three", "+3"), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := files(t, map[string]string{"a": "one\n", "b": "two\n"})
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			if got := changes(t, dir, tt.patch); strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Errorf("changed:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

// A patch that fails half way says what it did till then, and that only.
func TestChangedInPart(t *testing.T) {
	two := text("*** Update File: a", "@@", "-one", "+ONE", "*** Update File: b", "@@", "-two", "+TWO", "*** Add File: c", "+c")
	t.Run("the second fails", func(t *testing.T) {
		dir := files(t, map[string]string{"a": "one\n", "b": "two\n"})
		failRename(t, 2, errors.New("no luck"))
		if got, want := fmt.Sprint(changes(t, dir, two)), `[a: "one\n" -> "ONE\n"]`; got != want {
			t.Errorf("changed %s, want %s", got, want)
		}
	})
	t.Run("the first fails", func(t *testing.T) {
		dir := files(t, map[string]string{"a": "one\n", "b": "two\n"})
		failRename(t, 1, errors.New("no luck"))
		if got := changes(t, dir, two); got != nil {
			t.Errorf("changed %q, want nothing", got)
		}
	})
}

// A change may be half done itself. What is on disk counts, not what the
// change was to be.
func TestHalfDone(t *testing.T) {
	was := func(path, text string) change {
		return change{write: &target{path: path}, was: diff.TextOf(text, 0o644)}
	}
	t.Run("cut short, written in place", func(t *testing.T) {
		dir := files(t, map[string]string{"a": "o"})
		c := was(filepath.Join(dir, "a"), "one\n")
		c.text = "ONE\n"
		got := c.changed(false)
		if len(got) != 1 || got[0].Was.Text != "one\n" || got[0].Is.Text != "o" {
			t.Errorf("changed %+v, want one\\n to o", got)
		}
	})
	t.Run("moved, and the old one is still there", func(t *testing.T) {
		needsUser(t)
		dir := files(t, map[string]string{"ro/a": "one\n"})
		chmod(t, filepath.Join(dir, "ro"), 0o555)
		want := `[b: - -> "ONE\n"]`
		if got := fmt.Sprint(changes(t, dir, text("*** Update File: ro/a", "*** Move to: b", "@@", "-one", "+ONE"))); got != want {
			t.Errorf("changed %s, want %s", got, want)
		}
	})
}

// README.md for readme.md: where the disk takes them for one file, it is
// moved all the same.
func TestChangedSpelling(t *testing.T) {
	dir := files(t, map[string]string{"readme.md": "one\n"})
	if _, err := os.Lstat(filepath.Join(dir, "README.md")); err != nil {
		t.Skip("this disk tells upper case from lower case")
	}
	move := text("*** Update File: readme.md", "*** Move to: README.md", "@@", "-one", "+ONE")
	t.Run("renamed", func(t *testing.T) {
		want := `[README.md: - -> "ONE\n", from readme.md readme.md: "one\n" -> -]`
		if got := fmt.Sprint(changes(t, dir, move)); got != want {
			t.Errorf("changed %s, want %s", got, want)
		}
	})
	t.Run("written, not renamed", func(t *testing.T) {
		dir := files(t, map[string]string{"readme.md": "one\n"})
		failRename(t, 2, syscall.EACCES)
		want := `[readme.md: "one\n" -> "ONE\n"]`
		if got := fmt.Sprint(changes(t, dir, move)); got != want {
			t.Errorf("changed %s, want %s", got, want)
		}
	})
}
