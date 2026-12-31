package handoff

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/diff"
)

// Look is f.ID as the file is now.
func (f *File) Look() {
	f.ID = ""
	if v, _ := diff.Read(f.Path); v != nil {
		f.ID = v.ID
		if f.ID == "" {
			f.ID = "?" // it is there, and cannot be read
		}
	}
}

// Check is b with what became, since its notes were written, of the files it speaks of. A draft
// may lie about for a day, and the user, or the session it is from, goes on working. The model
// is told, and asks the disk; it is not kept from starting, for the user sees the draft.
//
// dir is where the new session works: what the notes name is looked for there, and in the
// directory of the session before.
func (b *Brief) Check(dir string) {
	b.From.Files = slices.Clone(b.From.Files)
	for i := range b.From.Files {
		f := &b.From.Files[i]
		was := f.ID
		now := *f
		now.Look()
		switch {
		case now.ID == was:
			f.Since = ""
		case now.ID == "":
			f.Since = "gone"
		case was == "":
			f.Since = "back"
		default:
			f.Since = "changed"
		}
	}
	b.From.Missing = nil
	for _, name := range named(b.Wrote) {
		if !there(name, dir) && !there(name, b.From.Dir) && !slices.ContainsFunc(b.From.Files, func(f File) bool {
			return f.Path == name || strings.HasSuffix(filepath.ToSlash(f.Path), "/"+name) // that is said of it already
		}) {
			b.From.Missing = append(b.From.Missing, name)
		}
	}
}

func there(name, dir string) bool {
	if !filepath.IsAbs(name) {
		if dir == "" {
			return false
		}
		name = filepath.Join(dir, name)
	}
	_, err := os.Lstat(name)
	return err == nil
}

var (
	quoted = regexp.MustCompile("`([^`\n]+)`")
	// path is what is a file's name and hardly anything else: with a / in it, and an ending.
	path = regexp.MustCompile(`^(?:\.{0,2}/)?(?:[^\s/:*?"'<>|$(){}\[\]=,;]+/)+[^\s/:*?"'<>|$(){}\[\]=,;]+\.[A-Za-z][A-Za-z0-9]{0,7}(?::\d+(?:-\d+)?)?$`)
	line = regexp.MustCompile(`:\d+(?:-\d+)?$`)
)

// named are the files that notes name between backquotes, each once. It passes over what may
// be something else: to say of a branch, or of a part of a URL, that it is not there would only
// be in the way.
func named(notes string) (names []string) {
	for _, m := range quoted.FindAllStringSubmatch(notes, -1) {
		if name := line.ReplaceAllString(m[1], ""); path.MatchString(m[1]) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}
