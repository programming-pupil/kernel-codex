package turndiff

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/diff"
	"github.com/programming-pupil/kernel-codex/patch"
)

// Commands change files too: asked to rename a function in four files, a
// model writes sed, or a small script, not four patches. They do not say
// what they changed. To look at every file before and after each command
// takes too long in a large repository. But the command's line names the
// files, as a rule: those are looked at.
//
// What the command does with a name nobody asks. A name taken wrongly, a
// file it only reads, costs a look, and is not in the diff: what is in
// there is what the disk says has changed. Codex does not look, and what
// commands change is not in its diff. It tells its gpt-5 models to edit
// files with apply_patch, "bulk mechanical rewrites" excepted; its gpt-6
// models it tells nothing of the kind (models-manager/models.json).

// watch is a file a running command names.
type watch struct {
	before *diff.Version
	users  int // the commands that name it
}

const (
	maxNames   = 1000    // words looked up for one command: a long script has many
	maxWatched = 1 << 20 // the size up to which a file is read each time a command names it
)

// Command counts a command the turn is about to run in dir, and looks at
// the files its line names. The caller calls what it returns once the
// command is through; or, with runsOn, leaves it running, and Finish looks
// again.
func (t *Tracker) Command(dir, line string) (done func(runsOn bool)) {
	if t == nil {
		return func(bool) {}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.commands++
	t.setRoot()
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // "" is where the program runs
	}
	var paths []string
	for _, path := range t.named(dir, line) {
		if w := t.watched[path]; w != nil {
			w.users++ // as it was before the first of them
		} else if v, ok := look(path); ok {
			t.watched[path] = &watch{v, 1}
		} else {
			continue
		}
		paths = append(paths, path)
	}
	return func(runsOn bool) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.look(paths)
		for _, path := range paths {
			if w := t.watched[path]; !runsOn {
				if w.users--; w.users == 0 {
					delete(t.watched, path)
				}
			}
		}
		t.tell(false)
	}
}

// look adds what has become of the files at paths, which are watched.
func (t *Tracker) look(paths []string) {
	gone := map[string]string{} // a file's contents, by git's name for them: where it was
	var came []string
	for _, path := range paths {
		now, ok := look(path)
		if !ok {
			continue // a directory by now, or something built
		}
		f := t.files[path]
		if f == nil {
			before := t.watched[path].before
			if diff.Same(before, now) {
				continue
			}
			f = &file{first: before, now: before}
			if before != nil {
				f.origin = path
			}
			t.files[path] = f
		}
		if f.now != nil && now == nil && f.now.Text != "" {
			gone[f.now.ID] = f.origin
		} else if f.now == nil && now != nil {
			came = append(came, path)
		}
		f.found(now)
	}
	// mv: one file went, and one with the same in it came.
	for _, path := range came {
		f := t.files[path]
		if origin, ok := gone[f.now.ID]; ok {
			f.origin = origin
			delete(gone, f.now.ID)
		}
	}
}

// look reads the file at path for a watch; nil if there is none. ok is
// false for what is not to be watched: what is no text, or is too large.
func look(path string) (v *diff.Version, ok bool) {
	if info, err := os.Lstat(path); err == nil && info.Size() > maxWatched {
		return nil, false
	}
	v, err := diff.Read(path)
	return v, err == nil && (v == nil || !v.Binary)
}

// quoted is a piece of a command line in quotes: a name with a space in it.
var quoted = regexp.MustCompile(`'[^'\n]+'|"[^"\n]+"`)

// words is the pieces of line that can be a path, each once.
func words(line string) []string {
	all := strings.FieldsFunc(line, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_-./+@", r)
	})
	for _, q := range quoted.FindAllString(line, -1) {
		all = append(all, q[1:len(q)-1])
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(w string) bool {
		defer func() { seen[w] = true }()
		return seen[w]
	})
}

// named is the files line may name, there or not: each of its words, taken
// from dir, or from a directory the line names (cd sub && …). Only those in
// the repository: a log in /tmp is not what the turn changed.
func (t *Tracker) named(dir, line string) []string {
	all := words(line)
	dirs := []string{dir}
	var paths []string
	var there []fs.FileInfo
	for i, tried := 0, 0; i < len(dirs); i++ {
		for _, word := range all {
			if tried++; tried > maxNames {
				return paths
			}
			path, info, err := patch.Locate(dirs[i], word)
			if err != nil || slices.Contains(paths, path) || slices.ContainsFunc(there, func(o fs.FileInfo) bool { return info != nil && os.SameFile(o, info) }) {
				continue // Main.go and main.go may be one
			}
			if info != nil {
				there = append(there, info)
				path = t.known(path)
			}
			switch name := t.name(path); {
			case info != nil && info.IsDir():
				if i == 0 {
					dirs = append(dirs, path)
				}
			case strings.HasPrefix(name, "/") || name == ".git" || strings.HasPrefix(name, ".git/"):
			default:
				paths = append(paths, path)
			}
		}
	}
	return paths
}
