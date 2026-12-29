// Package projectroot finds the project a directory is in: where its root is,
// and which folders lie between the two. The config looks there for .kcodex
// folders (Lesson 18), and agentsmd for the project's rules (Lesson 81); that
// they mean the same project is why it is written once.
package projectroot

import (
	"os"
	"path/filepath"
	"slices"
)

// Find walks up from dir to the nearest folder that holds one of the
// markers, and returns it with the marker. A .git folder counts only if
// it has a HEAD, like a repository; a .git file counts as it is (a linked
// worktree, a submodule). No markers: no root.
func Find(dir string, markers []string) (root, marker string) {
	for {
		for _, m := range markers {
			fi, err := os.Stat(filepath.Join(dir, m))
			if err != nil {
				continue
			}
			if m == ".git" && fi.IsDir() {
				if _, err := os.Stat(filepath.Join(dir, m, "HEAD")); err != nil {
					continue
				}
			}
			return dir, m
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ""
		}
		dir = parent
	}
}

// Down are the folders from root, which dir is in, down to dir, both
// included.
func Down(root, dir string) []string {
	var dirs []string
	for ; ; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
		if dir == root || dir == filepath.Dir(dir) {
			break
		}
	}
	slices.Reverse(dirs)
	return dirs
}
