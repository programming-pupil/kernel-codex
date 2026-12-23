package threadstore

import (
	"bytes"
	"encoding/json"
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
		h := has[i.Path]
		if h.based {
			// Its history starts in other files, up to a point (Lessons
			// 45, 46): read it all, and only it, the turns rolled back
			// past that point not.
			saved, err := rollout.LoadHistory(i.Path, l.dir)
			if errors.Is(err, fs.ErrNotExist) {
				return "", false, nil // gone since
			}
			if err != nil {
				return "", false, err
			}
			snip, ok := m.inLines(saved.Lines)
			return snip, ok, nil
		}
		if !h.has {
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

// hit is what the first pass found in a file: has, a line with the term;
// based, a first line that points at the history of other files
// (rollout.SessionMeta.HistoryBase): a fork's, or a session's rolled back
// (Lesson 46), whose own file holds little of its history.
type hit struct{ has, based bool }

// prefilter is what the first pass finds in the files of the sessions
// below root, by their .jsonl name: each read whole, compressed or not, by
// as many at once as there are CPUs; has says whether it has the term.
func prefilter(root string, has func([]byte) bool) (map[string]hit, error) {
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
		found = map[string]hit{}
		first error
		wg    sync.WaitGroup
	)
	work := make(chan string)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for path := range work {
				h, err := fileHas(path, has)
				mu.Lock()
				if err != nil && first == nil {
					first = err
				}
				if h.has || h.based {
					found[path] = h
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

// fileHas is what the first pass finds in the file of a session, path its
// .jsonl name.
func fileHas(path string, has func([]byte) bool) (hit, error) {
	f, err := rollout.OpenRead(path)
	if errors.Is(err, fs.ErrNotExist) {
		return hit{}, nil // gone since
	}
	if err != nil {
		return hit{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return hit{}, err
	}
	first, _, _ := bytes.Cut(b, []byte("\n"))
	var l struct {
		Payload struct {
			HistoryBase *rollout.HistoryPosition `json:"history_base"`
		} `json:"payload"`
	}
	based := json.Unmarshal(first, &l) == nil && l.Payload.HistoryBase != nil
	return hit{has: has(b), based: based}, nil
}
