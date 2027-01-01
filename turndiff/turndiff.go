// Package turndiff adds up what a turn's patches change: for each file,
// from what it was before the turn first touched it to what it is now. A
// file changed three times is one change; one changed and changed back is
// none.
//
// It does not ask git. git diff compares with the index: it shows what the
// user had not staged before the turn, leaves out files git does not know
// yet, and says nothing outside a repository. The patches say themselves
// what they changed (patch.RunChanges), and that is what is added up.
// Codex's TurnDiffTracker does the same (core/src/turn_diff_tracker.rs).
//
// A command says nothing of what it changes. The files its line names are
// looked at before it runs and after (command.go); one it changes without
// naming it is not in the diff, which says how many commands ran.
package turndiff

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/programming-pupil/kernel-codex/diff"
	"github.com/programming-pupil/kernel-codex/patch"
)

// Diff is what a turn has changed so far.
type Diff struct {
	// Text is the diff as git writes it, for git apply, or git apply -R,
	// at the root of the repository. "": nothing is changed.
	Text  string
	Files []File // what is in it, sorted by path
	// Root is what the paths are from. "": there are none.
	Root string
	// SameFiles says that it has the files of the last one reported, each as it was there: a
	// line more or less is all that is new. Lesson 109.
	SameFiles bool
	// Commands is how many commands the turn ran: they may have changed
	// more than the diff shows.
	Commands int
}

// File is a file in a Diff.
type File struct {
	Status  string // "A" added, "D" deleted, "M" modified, "R" renamed, perhaps modified too
	Path    string // from the root of the repository; a file outside it: the whole path
	From    string // of a renamed file, the old path
	Added   int    // lines
	Deleted int
	Binary  bool // what is in it is not shown
	// Other says that something other than a patch changed the file during
	// the turn, alone or too: a command, or the user in an editor. The
	// diff has it all.
	Other bool
}

// String is f in a list of changes: "M main.go +3 -1", "R new.go from
// old.go +0 -0".
func (f File) String() string {
	s := f.Status + " " + f.Path
	if f.From != "" {
		s += " from " + f.From
	}
	if f.Binary {
		return s + " (binary)"
	}
	return fmt.Sprintf("%s +%d -%d", s, f.Added, f.Deleted)
}

// Tracker adds up the changes of one turn. Its methods may be called at
// the same time. A nil *Tracker runs patches and keeps nothing.
type Tracker struct {
	cwd    string
	report func(Diff)

	mu       sync.Mutex // held while a patch runs: the next starts from what this one left
	root     string     // what paths are shown from; set by the first patch
	files    map[string]*file
	watched  map[string]*watch // command.go
	commands int
	reported Diff // the last one
}

// file is what became of one path.
type file struct {
	// first is what was there before the turn, now what is there since the
	// last change; nil: no file.
	first, now *diff.Version
	// origin is the path whose file this is, if the turn moved it here;
	// its own path if it was here all along; "" if the turn made it.
	origin string
	other  bool // File.Other
	shown  shown
}

// shown is the diff of a file as last worked out: with many files, only
// the one just changed is worked out again.
type shown struct {
	f              diff.File
	text           string
	added, deleted int
}

// New is the Tracker of a turn that runs in cwd. report gets the diff each
// time it changes, from the goroutine that changed it; not twice the same.
func New(cwd string, report func(Diff)) *Tracker {
	return &Tracker{cwd: cwd, report: report, files: map[string]*file{}, watched: map[string]*watch{}}
}

// Patch runs a patch, as patch.Run does, and adds what it changed. A patch
// that fails half way has changed something all the same: that counts, and
// what it did not get to does not.
func (t *Tracker) Patch(ctx context.Context, dir, text string) (string, error) {
	return t.PatchBy(ctx, patch.Way{}, dir, text)
}

// PatchBy is Patch of a patch that gets to the files by way. Lesson 118.
func (t *Tracker) PatchBy(ctx context.Context, way patch.Way, dir, text string) (string, error) {
	if t == nil {
		out, _, err := way.Run(ctx, dir, text)
		return out, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // "" is where the program runs
	}
	out, changes, err := way.Run(ctx, dir, text)
	if len(changes) > 0 {
		t.add(changes)
		t.tell(false)
	}
	return out, err
}

// Finish takes a last look at the files the patches changed, as the turn
// ends: go fmt may have run over them since, or the user's editor. Codex
// does not look: what it reports is what its last patch left.
func (t *Tracker) Finish() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.look(slices.Sorted(maps.Keys(t.watched))) // of commands that run on
	for path, f := range t.files {
		if f.now == nil && t.known(path) != path {
			continue // README.md, once readme.md: the disk finds it by both names
		}
		now, _ := diff.Read(path) // one that cannot be read says so
		f.found(now)
	}
	t.tell(true)
}

// add puts one patch's changes on top of those before.
func (t *Tracker) add(changes []patch.Change) {
	t.setRoot()
	// First what each file was before the patch: a move is two changes,
	// and the new place must know where the old one came from.
	at := make([]*file, len(changes))
	for i, c := range changes {
		path := c.Path
		if c.Was != nil {
			path = t.known(path)
		}
		f := t.files[path]
		if f == nil {
			f = &file{first: c.Was, now: c.Was}
			if c.Was != nil {
				f.origin = path
			}
			t.files[path] = f
		}
		f.found(c.Was)
		at[i] = f
	}
	for i, c := range changes {
		f := at[i]
		switch {
		case c.Is == nil:
			f.origin = ""
		case c.From != "":
			// Its own change comes after this one: it still knows.
			f.origin = t.files[t.known(c.From)].origin
		}
		f.now = c.Is
	}
}

// found takes in what the file is found to be: not what the last patch
// left, if something else has changed it since. Codex does not compare: it
// goes on from its own copy, whatever is there.
func (f *file) found(v *diff.Version) {
	if diff.Same(f.now, v) {
		return
	}
	if f.now == nil || v == nil {
		f.origin = "" // it went, or another came
	}
	f.now, f.other = v, true
}

// known is the name path's file goes by here: on a disk that does not tell
// upper case from lower case, Main.go may be the main.go of before.
func (t *Tracker) known(path string) string {
	if f := t.files[path]; f != nil && f.now != nil {
		return path
	}
	for other, f := range t.files {
		if f.now != nil && other != path && strings.EqualFold(other, path) && oneFile(other, path) {
			return other
		}
	}
	return path
}

// oneFile says whether a and b, the same but for upper and lower case, are
// one file: both are it, or both are gone with it.
func oneFile(a, b string) bool {
	x, errX := os.Lstat(a)
	y, errY := os.Lstat(b)
	if errX != nil || errY != nil {
		return errX != nil && errY != nil
	}
	return os.SameFile(x, y)
}

// tell reports the diff, unless it is the one reported last. One that has
// become empty is reported: whoever shows the old one must take it away.
// How many commands ran is no change of it, but the last one says so.
func (t *Tracker) tell(last bool) {
	d, r := t.diff(), t.reported
	if d.Text == "" && r.Text == "" ||
		d.Text == r.Text && slices.Equal(d.Files, r.Files) && (d.Commands == r.Commands || !last) {
		return
	}
	d.SameFiles = slices.EqualFunc(d.Files, r.Files, func(a, b File) bool {
		return a.Status == b.Status && a.Path == b.Path && a.From == b.From
	})
	t.reported = d
	if t.report != nil {
		t.report(d)
	}
}

// diff is the changes so far, put together.
func (t *Tracker) diff() Diff {
	d := Diff{Commands: t.commands}
	// A file that was moved is one change, not two: its old place is told
	// with the new one.
	moved := map[string]bool{}
	for path, f := range t.files {
		if t.renamed(path, f) {
			moved[f.origin] = true
		}
	}
	var b strings.Builder
	for _, path := range slices.Sorted(maps.Keys(t.files)) {
		f := t.files[path]
		change := diff.File{From: inDiff(t.name(path)), Old: f.first, New: f.now}
		change.To = change.From
		out := File{Path: t.name(path), Status: "M", Other: f.other}
		switch {
		case moved[path]:
			continue
		case t.renamed(path, f):
			old := t.files[f.origin]
			change.From, change.Old = inDiff(t.name(f.origin)), old.first
			out.Status, out.From, out.Other = "R", t.name(f.origin), f.other || old.other
		case f.first == nil && f.now == nil, diff.Same(f.first, f.now):
			continue
		case f.first == nil:
			out.Status = "A"
		case f.now == nil:
			out.Status = "D"
		}
		if f.shown.f != change {
			f.shown.f = change
			f.shown.text, f.shown.added, f.shown.deleted = change.Git()
		}
		b.WriteString(f.shown.text)
		out.Added, out.Deleted = f.shown.added, f.shown.deleted
		out.Binary = binary(change.Old) || binary(change.New)
		d.Files = append(d.Files, out)
	}
	if d.Text = b.String(); d.Files != nil {
		d.Root = t.root
	}
	return d
}

// renamed says whether the file at path is one the turn moved there. Moved
// onto a file that was there before, it is not: that one is changed, and
// the old one deleted. Nor is it if the old path has a file again.
func (t *Tracker) renamed(path string, f *file) bool {
	if f.first != nil || f.now == nil || f.origin == "" || f.origin == path {
		return false
	}
	old := t.files[f.origin]
	return old.first != nil && old.now == nil
}

func binary(v *diff.Version) bool { return v != nil && v.Binary }

func (t *Tracker) setRoot() {
	if t.root == "" {
		t.root = root(t.cwd)
	}
}

// name is path as the diff shows it: from the root, with slashes. A file
// outside the root goes by its whole path.
func (t *Tracker) name(path string) string {
	rel, err := filepath.Rel(t.root, path)
	if err != nil || !filepath.IsLocal(rel) {
		rel = path
	}
	return filepath.ToSlash(rel)
}

// inDiff is a name after a/ or b/: git drops the slash a whole path starts
// with.
func inDiff(name string) string { return strings.TrimPrefix(name, "/") }

// root is the directory the diff's paths are taken from: the repository
// dir is in, so that git apply, run there, finds the files; dir itself if
// it is in none. Codex's diff is the same (core/src/session/turn.rs).
func root(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // "" is where the program runs, by the name it was given: maybe a link's
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real // as the patches' paths are
	}
	for up := dir; ; up = filepath.Dir(up) {
		// A directory; in a worktree or a submodule, a file.
		if _, err := os.Lstat(filepath.Join(up, ".git")); err == nil {
			return up
		}
		if up == filepath.Dir(up) {
			return dir
		}
	}
}

// Notes is what the diff does not say for itself, a line each: which files
// something else changed too, and that commands ran.
func (d Diff) Notes() []string {
	var notes, other []string
	for _, f := range d.Files {
		if f.Other {
			other = append(other, f.Path)
		}
	}
	if other != nil {
		notes = append(notes, "Something other than a patch changed "+strings.Join(other, ", ")+": a command, or you. The diff has that too.")
	}
	if d.Commands > 0 {
		ran := "A command ran too. If it"
		if d.Commands > 1 {
			ran = fmt.Sprintf("%d commands ran too. If they", d.Commands)
		}
		notes = append(notes, ran+" changed other files, the diff does not have them.")
	}
	return notes
}
