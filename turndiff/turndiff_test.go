package turndiff

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/internal/gittest"
)

// step is something that happens in a turn, in the turn's directory.
type step func(t *testing.T, tr *Tracker, dir string)

// patched runs a patch that must go well.
func patched(lines ...string) step {
	return func(t *testing.T, tr *Tracker, dir string) {
		t.Helper()
		if _, err := tr.Patch(t.Context(), dir, patchOf(lines...)); err != nil {
			t.Fatal(err)
		}
	}
}

func patchOf(lines ...string) string {
	return "*** Begin Patch\n" + strings.Join(lines, "\n") + "\n*** End Patch"
}

// refused runs a patch that must fail.
func refused(lines ...string) step {
	return func(t *testing.T, tr *Tracker, dir string) {
		t.Helper()
		if _, err := tr.Patch(t.Context(), dir, patchOf(lines...)); err == nil {
			t.Fatal("the patch went well")
		}
	}
}

// elsewhere is something other than a patch writing a file.
func elsewhere(name, text string) step {
	return func(t *testing.T, _ *Tracker, dir string) {
		t.Helper()
		put(t, dir, name, text)
	}
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func removed(name string) step {
	return func(t *testing.T, _ *Tracker, dir string) {
		t.Helper()
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func runnable(name string) step {
	return func(t *testing.T, _ *Tracker, dir string) {
		t.Helper()
		if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// list is d's files, a line each: "R b from a +1 -1, other".
func list(d Diff) string {
	var lines []string
	for _, f := range d.Files {
		line := f.String()
		if f.Other {
			line += ", other"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			if e != nil && e.Name() == ".git" {
				return fs.SkipDir
			}
			return err
		}
		b, err := os.ReadFile(filepath.Join(dir, path))
		got[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// What a turn did is told as a whole, whatever the steps it took; and git
// apply -R takes the whole back.
func TestTurn(t *testing.T) {
	before := map[string]string{"a": "1\n2\n3\n", "b": "bee\n", "sub/c": "sea\n"}
	for _, tt := range []struct {
		name  string
		steps []step
		want  string
	}{
		{"three changes to a file", []step{
			patched("*** Update File: a", "@@", "-1", "+one"),
			patched("*** Update File: a", "@@", "-2", "+two"),
			patched("*** Update File: a", "@@", "-one", "+ONE"),
		}, "M a +2 -2"},
		{"changed and changed back", []step{
			patched("*** Update File: a", "@@", "-1", "+one"),
			patched("*** Update File: a", "@@", "-one", "+1"),
		}, ""},
		{"added, then changed", []step{
			patched("*** Add File: new", "+x", "+y"),
			patched("*** Update File: new", "@@", "-x", "+X", "+Z"),
		}, "A new +3 -0"},
		{"added, then deleted", []step{
			patched("*** Add File: new", "+x"),
			patched("*** Delete File: new"),
		}, ""},
		{"changed, then deleted", []step{
			patched("*** Update File: a", "@@", "-1", "+one"),
			patched("*** Delete File: a"),
		}, "D a +0 -3"},
		{"deleted, then written anew", []step{
			patched("*** Delete File: a"),
			patched("*** Add File: a", "+1", "+2", "+4"),
		}, "M a +1 -1"},
		{"written over", []step{patched("*** Add File: a", "+1", "+2", "+4")}, "M a +1 -1"},

		{"moved", []step{patched("*** Update File: a", "*** Move to: d/z", "@@", "-1", "+one")}, "R d/z from a +1 -1"},
		{"moved as it is", []step{patched("*** Update File: a", "*** Move to: z", "@@", " 1")}, "R z from a +0 -0"},
		{"changed, moved, changed", []step{
			patched("*** Update File: a", "@@", "-1", "+one"),
			patched("*** Update File: a", "*** Move to: y", "@@", "-2", "+two"),
			patched("*** Update File: y", "*** Move to: z", "@@", "-3", "+three"),
		}, "R z from a +3 -3"},
		{"moved there and back", []step{
			patched("*** Update File: a", "*** Move to: z", "@@", "-1", "+one"),
			patched("*** Update File: z", "*** Move to: a", "@@", "-one", "+1"),
		}, ""},
		{"moved onto a file", []step{patched("*** Update File: a", "*** Move to: b", "@@", "-1", "+one")}, "D a +0 -3\nM b +3 -1"},
		{"moved, and the old path used again", []step{
			patched("*** Update File: a", "*** Move to: z", "@@", "-1", "+one"),
			patched("*** Add File: a", "+other"),
		}, "M a +1 -3\nA z +3 -0"},
		{"a new file, moved", []step{
			patched("*** Add File: new", "+x"),
			patched("*** Update File: new", "*** Move to: z", "@@", "-x", "+y"),
		}, "A z +1 -0"},
		{"deleted, written anew, moved", []step{ // not the file that was there
			patched("*** Delete File: a"),
			patched("*** Add File: a", "+1", "+2", "+4"),
			patched("*** Update File: a", "*** Move to: z", "@@", "-4", "+5"),
		}, "D a +0 -3\nA z +3 -0"},
		{"two files change places", []step{
			patched("*** Update File: a", "*** Move to: t", "@@", " 1"),
			patched("*** Update File: b", "*** Move to: a", "@@", " bee"),
			patched("*** Update File: t", "*** Move to: b", "@@", " 1"),
		}, "M a +1 -3\nM b +3 -1"},

		{"a patch that does not fit changes nothing", []step{
			patched("*** Update File: a", "@@", "-1", "+one"),
			refused("*** Update File: b", "@@", "-bee", "+B", "*** Update File: a", "@@", "-1", "+uno"),
		}, "M a +1 -1"},
		{"several files, by name", []step{
			patched("*** Add File: z", "+z", "*** Delete File: sub/c", "*** Update File: b", "@@", "-bee", "+B"),
		}, "M b +1 -1\nD sub/c +0 -1\nA z +1 -0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range before {
				put(t, dir, name, text)
			}
			gittest.Commit(t, dir)
			var last Diff
			tr := New(dir, func(d Diff) { last = d })
			for _, step := range tt.steps {
				step(t, tr, dir)
			}
			tr.Finish()
			if got := list(last); got != tt.want {
				t.Errorf("the turn changed:\n%s\nwant:\n%s\nthe diff:\n%s", got, tt.want, last.Text)
			}
			if last.Text == "" {
				return
			}
			put(t, dir, ".git/turn.diff", last.Text)
			gittest.Run(t, dir, "apply", "-R", "--whitespace=nowarn", ".git/turn.diff")
			if got := tree(t, dir); !maps.Equal(got, before) {
				t.Errorf("taken back, the files are\n%q, want\n%q", got, before)
			}
		})
	}
}

// Something else changes a file in the middle of the turn, or after the
// last patch. The diff is of what is on disk; it says that the patches did
// not do it all.
func TestOther(t *testing.T) {
	mine := patched("*** Update File: a", "@@", "-1", "+one")
	for _, tt := range []struct {
		name  string
		steps []step
		want  string
	}{
		{"before the first patch", []step{elsewhere("a", "1\n2\n3\n4\n"), mine}, "M a +1 -1"},
		{"between two patches", []step{mine, elsewhere("a", "one\n2\n3\n4\n"), patched("*** Update File: a", "@@", "-2", "+two")}, "M a +3 -2, other"},
		{"after the last patch", []step{mine, elsewhere("a", "one\nTWO\n3\n")}, "M a +2 -2, other"},
		{"back to what it was", []step{mine, elsewhere("a", "1\n2\n3\n")}, ""},
		{"written again, the same", []step{mine, elsewhere("a", "one\n2\n3\n")}, "M a +1 -1"},
		{"gone", []step{mine, removed("a")}, "D a +0 -3, other"},
		{"a new one in place of one deleted", []step{patched("*** Delete File: a"), elsewhere("a", "x\n")}, "M a +1 -3, other"},
		{"another one in place of one moved", []step{ // what was moved here is gone
			patched("*** Update File: a", "*** Move to: z", "@@", "-1", "+one"), removed("z"),
			patched("*** Add File: z", "+x")}, "D a +0 -3\nA z +1 -0, other"},
		{"made to run", []step{mine, runnable("a")}, "M a +1 -1, other"},
		{"only made to run", []step{patched("*** Update File: a", "@@", " 1"), runnable("a")}, "M a +0 -0, other"},
		{"a file no patch touched", []step{mine, elsewhere("b", "B\n")}, "M a +1 -1"},
		{"binary now", []step{mine, elsewhere("a", "\x00")}, "M a (binary), other"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "a", "1\n2\n3\n")
			put(t, dir, "b", "bee\n")
			var last Diff
			tr := New(dir, func(d Diff) { last = d })
			for _, step := range tt.steps {
				step(t, tr, dir)
			}
			tr.Finish()
			if got := list(last); got != tt.want {
				t.Errorf("the turn changed:\n%s\nwant:\n%s\nthe diff:\n%s", got, tt.want, last.Text)
			}
		})
	}
}

// The diff is reported when it changes, and only then: also when nothing
// is left of it.
func TestReports(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a", "1\n")
	var got []string
	tr := New(dir, func(d Diff) { got = append(got, list(d)) })
	run := func(steps ...step) {
		for _, s := range steps {
			s(t, tr, dir)
		}
	}
	run(patched("*** Add File: new", "+x"), patched("*** Delete File: new"))
	tr.Command(dir, "ls")(false) // changes nothing
	run(refused("*** Update File: a", "@@", "-2", "+3"), patched("*** Update File: a", "@@", " 1"))
	run(patched("*** Update File: a", "@@", "-1", "+2"))
	tr.Finish()
	tr.Finish()
	if want := []string{"A new +1 -0", "", "M a +1 -1"}; !slices.Equal(got, want) {
		t.Errorf("reported %q, want %q", got, want)
	}

	got = nil
	tr = New(dir, func(d Diff) { got = append(got, fmt.Sprint(d.Commands)) })
	tr.Command(dir, "ls")(false)
	tr.Finish() // no patch: nothing to say
	run(patched("*** Update File: a", "@@", "-2", "+3"))
	tr.Command(dir, "ls")(false)
	tr.Finish()
	if want := []string{"1", "2"}; !slices.Equal(got, want) {
		t.Errorf("reported with %q commands, want %q", got, want)
	}
}

// A line more is no other file: who keeps the list alone has nothing to write. Lesson 109.
func TestSameFiles(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a", "1\n")
	put(t, dir, "b", "1\n")
	var got []bool
	tr := New(dir, func(d Diff) { got = append(got, d.SameFiles) })
	for _, s := range []step{
		patched("*** Update File: a", "@@", "-1", "+2"),
		patched("*** Update File: a", "@@", "-2", "+3"), // the same
		patched("*** Delete File: a"),
		patched("*** Update File: b", "@@", "-1", "+2"),
		patched("*** Update File: b", "@@", "-2", "+3"), // the same
	} {
		s(t, tr, dir)
	}
	if want := []bool{false, true, false, false, true}; !slices.Equal(got, want) {
		t.Errorf("the same files as before: %v, want %v", got, want)
	}
}

// Paths are taken from the root of the repository, not from where the turn
// runs: git apply looks for them there.
func TestRoot(t *testing.T) {
	change := patched("*** Add File: x", "+x")
	diffIn := func(t *testing.T, cwd string) Diff {
		var last Diff
		change(t, New(cwd, func(d Diff) { last = d }), cwd)
		return last
	}
	repo := t.TempDir()
	put(t, repo, ".git/HEAD", "")
	put(t, repo, "sub/dir/y", "")
	put(t, repo, "tree/.git", "gitdir: elsewhere\n") // a worktree's is a file
	if got := list(diffIn(t, filepath.Join(repo, "sub/dir"))); got != "A sub/dir/x +1 -0" {
		t.Errorf("in a repository: %q", got)
	}
	if got := list(diffIn(t, filepath.Join(repo, "tree"))); got != "A x +1 -0" {
		t.Errorf("in a worktree: %q", got)
	}
	plain := t.TempDir()
	if got := list(diffIn(t, plain)); got != "A x +1 -0" {
		t.Errorf("in no repository: %q", got)
	}

	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(plain, link); err != nil {
		t.Fatal(err)
	}
	put(t, plain, "x", "y\n")
	if got := list(diffIn(t, link)); got != "M x +1 -1" {
		t.Errorf("through a link: %q", got)
	}
	put(t, plain, "x", "y\n")
	t.Chdir(link) // $PWD keeps the link's name
	if got := list(diffIn(t, "")); got != "M x +1 -1" {
		t.Errorf("where the program runs, through a link: %q", got)
	}

	// A file outside goes by its whole path.
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.ToSlash(filepath.Join(other, "x"))
	var last Diff
	patched("*** Add File: "+out, "+x")(t, New(repo, func(d Diff) { last = d }), repo)
	if got, want := list(last), "A "+out+" +1 -0"; got != want {
		t.Errorf("outside: %q, want %q", got, want)
	}
	if want := "+++ b" + out + "\n"; !strings.Contains(last.Text, want) {
		t.Errorf("the diff has no %q:\n%s", want, last.Text)
	}
}

// README.md for readme.md, on a disk that takes them for one file.
func TestSpelling(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "readme.md", "1\n2\n")
	if _, err := os.Lstat(filepath.Join(dir, "README.md")); err != nil {
		t.Skip("this disk tells upper case from lower case")
	}
	var last Diff
	turn := func(steps ...step) string {
		t.Helper()
		last = Diff{}
		tr := New(dir, func(d Diff) { last = d })
		for _, s := range steps {
			s(t, tr, dir)
		}
		tr.Finish()
		return list(last)
	}
	if got, want := turn(patched("*** Update File: readme.md", "*** Move to: README.md", "@@", "-1", "+one")), "R README.md from readme.md +1 -1"; got != want {
		t.Errorf("renamed: %q, want %q", got, want)
	}
	if got, want := turn(
		patched("*** Update File: README.md", "@@", "-one", "+1"),
		patched("*** Update File: Readme.md", "@@", "-2", "+two"),
	), "M README.md +2 -2"; got != want {
		t.Errorf("by two names: %q, want %q", got, want)
	}
	if got, want := turn(
		patched("*** Update File: README.md", "@@", "-1", "+one"),
		patched("*** Delete File: readme.md"),
	), "D README.md +0 -2"; got != want {
		t.Errorf("deleted by another name: %q, want %q", got, want)
	}
}

// Two patches at once: none is lost, and the reports come in order.
func TestAtOnce(t *testing.T) {
	dir := t.TempDir()
	var got []int
	tr := New(dir, func(d Diff) { got = append(got, len(d.Files)) })
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			tr.Command(dir, "ls")(false)
			if _, err := tr.Patch(t.Context(), dir, patchOf(fmt.Sprintf("*** Add File: f%02d", i), "+x")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	want := make([]int, 20)
	for i := range want {
		want[i] = i + 1
	}
	if !slices.Equal(got, want) {
		t.Errorf("files in the reports: %v, want %v", got, want)
	}
}

// Stopped before it began, a patch changes nothing and reports nothing.
func TestStopped(t *testing.T) {
	dir := t.TempDir()
	tr := New(dir, func(d Diff) { t.Errorf("reported %s", list(d)) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.Patch(ctx, dir, patchOf("*** Add File: x", "+x")); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want %v", err, context.Canceled)
	}
	tr.Finish()
}

func TestNil(t *testing.T) {
	var tr *Tracker
	dir := t.TempDir()
	patched("*** Add File: x", "+x")(t, tr, dir)
	tr.Command(dir, "ls")(false)
	tr.Finish()
	if got := tree(t, dir); got["x"] != "x\n" {
		t.Errorf("files after: %q", got)
	}
}

func TestNotes(t *testing.T) {
	d := Diff{Files: []File{{Path: "a", Other: true}, {Path: "b"}, {Path: "c", Other: true}}, Commands: 2}
	want := []string{
		"Something other than a patch changed a, c: a command, or you. The diff has that too.",
		"2 commands ran too. If they changed other files, the diff does not have them.",
	}
	if got := d.Notes(); !slices.Equal(got, want) {
		t.Errorf("notes %q, want %q", got, want)
	}
	if got := (Diff{Files: []File{{Path: "b"}}}).Notes(); got != nil {
		t.Errorf("notes %q, want none", got)
	}
}
