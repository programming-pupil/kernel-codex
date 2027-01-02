// Package whereis says which file a path leads to (Lesson 118).
//
// A path is a string; what may be read or written is a file. One file has any number of paths: with
// .. in them, through links, in big letters on a disk that does not care, with /tmp for /private/tmp.
// To compare strings is to be wrong about some of them, and each place in kcodex that did it was wrong
// about others. So it is done here, once: step by step as the system goes, and of each folder on the way
// it is noted which one it is, not what it is called.
package whereis

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
)

// maxLinks is how many links are followed on one way. Linux stops at 40, macOS at 32.
const maxLinks = 64

var errLoop = errors.New("its links lead round and round")

// Of is where path, which is absolute, leads, with every link followed, also one to what is not there:
// whoever writes to that makes it there. What is not there has no ID. An error says that nobody can
// tell: a link goes round, or a folder on the way is not to be looked into.
func Of(path string) (access.Place, error) { return walk(path, true) }

// Name is Of, but for the last link: it is where that stands, and not what it leads to. Who removes a
// link, or puts another file in its place, touches nothing else.
func Name(path string) (access.Place, error) { return walk(path, strings.HasSuffix(path, "/")) }

func walk(path string, last bool) (access.Place, error) {
	if !filepath.IsAbs(path) {
		return access.Place{}, &fs.PathError{Op: "find", Path: path, Err: errors.New("it is not an absolute path")}
	}
	top := filepath.VolumeName(path) + string(filepath.Separator)
	info, err := os.Lstat(top)
	if err != nil {
		return access.Place{}, err
	}
	steps := []access.Step{{Name: top, ID: ID(info, top)}}
	at := []string{top} // the path of each step
	var through []access.ID
	var via []string
	todo := names(path[len(top)-1:])
	links := 0
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		now := steps[len(steps)-1]
		if name == ".." {
			if now.ID == "" { // the system goes through no folder that is not there, not even to come back
				return access.Place{}, &fs.PathError{Op: "find", Path: path, Err: fs.ErrNotExist}
			}
			if len(steps) > 1 {
				steps, at = steps[:len(steps)-1], at[:len(at)-1]
			}
			continue
		}
		next := filepath.Join(at[len(at)-1], name)
		step := access.Step{Name: name}
		if now.ID != "" {
			info, err := os.Lstat(next)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return access.Place{}, err
			case info.Mode()&fs.ModeSymlink != 0 && (last || len(todo) > 0):
				if links++; links > maxLinks {
					return access.Place{}, &fs.PathError{Op: "find", Path: path, Err: errLoop}
				}
				to, err := os.Readlink(next)
				if err != nil {
					return access.Place{}, err
				}
				through, via = append(through, ID(info, next)), append(via, next)
				if filepath.IsAbs(to) {
					steps, at = steps[:1], at[:1]
				}
				todo = append(names(to), todo...)
				continue
			default:
				step.ID = ID(info, next)
				step.Also = spelled(at[len(at)-1], name, step.ID)
			}
		}
		steps, at = append(steps, step), append(at, next)
	}
	return access.Place{Path: at[len(at)-1], Steps: steps, Links: through, Via: via}, nil
}

// names are the names in path, without those that lead nowhere else.
func names(path string) []string {
	return slices.DeleteFunc(strings.Split(path, string(filepath.Separator)), func(s string) bool { return s == "" || s == "." })
}

// spelled are the names that the file id has in dir, if name is not one of them: then the disk took
// name for another. What access knows of that, it sees by itself; letters that are not in ASCII may do
// more than it knows.
func spelled(dir, name string, id access.ID) (also []string) {
	if !slices.ContainsFunc([]byte(name), func(b byte) bool { return b >= 0x80 }) {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	all, err := f.Readdirnames(-1)
	if err != nil || slices.Contains(all, name) {
		return nil
	}
	for _, n := range all {
		if info, err := os.Lstat(filepath.Join(dir, n)); err == nil && ID(info, filepath.Join(dir, n)) == id {
			also = append(also, n)
		}
	}
	return also
}

// Real is the path that Of comes to. If nobody can tell, it is path as it was.
func Real(path string) string {
	p, err := Of(path)
	if err != nil {
		return path
	}
	return p.Path
}
