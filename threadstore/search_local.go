package threadstore

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Search searches the files of the sessions (Lesson 44), in two passes,
// as Codex's local store does:
//
//  1. every file, as many at once as there are CPUs, for a line with the
//     term as it is written in a file, JSON-escaped, in any case
//     (prefilter): the sessions that may have said it. Codex has
//     ripgrep do this (rg --fixed-strings --ignore-case), and reads the
//     files one by one itself if there is no rg;
//  2. those, in the order of the list, read again for the term said: in
//     a message of the user's, or of the model's (matcher.inFile), until
//     the page is full. The first pass finds a JSON key, a tool's
//     output, a setting too: the second passes those by.
func (l *Local) Search(p SearchParams) (*SearchPage, error) {
	m, err := newMatcher(p.Term)
	if err != nil {
		return nil, err
	}
	rows, err := l.rows()
	if err != nil {
		return nil, err
	}
	names, err := rollout.Names(l.dir)
	if err != nil {
		return nil, err
	}
	all, err := sorted(infos(rows, names), ListParams{Sort: p.Sort, Cursor: p.Cursor, Archived: p.Archived})
	if err != nil {
		return nil, err
	}
	root := l.dir
	if p.Archived {
		root = rollout.ArchivedDir(l.dir)
	}
	has, err := prefilter(root, m.line)
	if err != nil {
		return nil, err
	}
	return searchSorted(all, p, func(i ThreadInfo) (string, bool, error) {
		if !has[i.Path] {
			return "", false, nil
		}
		f, err := rollout.OpenRead(i.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil // gone since
		}
		if err != nil {
			return "", false, err
		}
		defer f.Close()
		return m.inFile(f)
	})
}

// prefilter are the files of the sessions below root, by their .jsonl
// name, that has says have it: each read whole, compressed or not, by as
// many at once as there are CPUs.
func prefilter(root string, has func([]byte) bool) (map[string]bool, error) {
	var paths []string
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll // none yet
			}
			return err
		}
		if d.IsDir() || rollout.IDFromPath(path) == "" {
			return nil
		}
		// By its .jsonl name: read by OpenRead, whichever file is there
		// when it is read, one being compressed meanwhile too (Lesson 43).
		if plain := rollout.PlainPath(path); !seen[plain] {
			seen[plain] = true
			paths = append(paths, plain)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var (
		mu    sync.Mutex
		found = map[string]bool{}
		first error
		wg    sync.WaitGroup
	)
	work := make(chan string)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for path := range work {
				ok, err := fileHas(path, has)
				mu.Lock()
				if err != nil && first == nil {
					first = err
				}
				if ok {
					found[path] = true
				}
				mu.Unlock()
			}
		})
	}
	for _, path := range paths {
		work <- path
	}
	close(work)
	wg.Wait()
	return found, first
}

// fileHas: has says the file of a session has it, path its .jsonl name.
func fileHas(path string, has func([]byte) bool) (bool, error) {
	f, err := rollout.OpenRead(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // gone since
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return false, err
	}
	return has(b), nil
}
