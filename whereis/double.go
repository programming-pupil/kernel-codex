package whereis

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/access"
)

// Double says whether the disk has another file or folder that is called as path is but for small and big letters,
// Docs and docs, or has one next to a folder that path is in. Most disks of a Mac take one for the other, and then there
// is no other; but one can be made that does not, and the sandbox of macOS does on those too (Lesson 120). known is what
// was found before, by path.
func Double(path string, known map[string]bool) bool {
	dir, name := filepath.Dir(path), filepath.Base(path)
	if dir == path {
		return false
	}
	is, ok := known[path]
	if !ok {
		is = Double(dir, known) || double(dir, name)
		known[path] = is
	}
	return is
}

func double(dir, name string) bool {
	other := strings.Map(func(r rune) rune {
		if unicode.IsUpper(r) {
			return unicode.ToLower(r)
		}
		return unicode.ToUpper(r)
	}, name)
	if other == name {
		return false
	}
	this, err := os.Lstat(filepath.Join(dir, name))
	if that, no := os.Lstat(filepath.Join(dir, other)); err == nil && no == nil && os.SameFile(this, that) {
		return false // the disk takes one for the other, which most do: there is no need to look at what is in dir
	}
	all, no := os.ReadDir(dir)
	if no != nil {
		return false
	}
	for _, e := range all {
		if e.Name() == name || !access.SameName(e.Name(), name) {
			continue
		}
		if info, no := e.Info(); err != nil || no != nil || !os.SameFile(this, info) {
			return true
		}
	}
	return false
}
