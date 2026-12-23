package state

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 44: a list of the sessions is read from the index, but not from
// the index alone. The index only knows what the kcodex that keep it have
// told it (Sync): a file written by a kcodex from before Lesson 42, or by
// a program that gives kcodex.Config no Index, is not in it; a row read
// before its file was written to again is behind. A list from the rows
// alone would leave out the one and show the other as it was. Refresh
// puts the index right first, at the cost of a look at each file's size
// and time: only those changed or unknown are read. Codex's list does the
// same before it asks its database ("Filesystem-first listing ... so we
// can repair stale/missing SQLite rows", rollout's recorder.rs), for the
// newest files only, twice a page of them (Lesson 44's fifth part says
// why kcodex looks at them all).

// Refreshed says what Refresh did: how many files it read, and how many
// rows it dropped, their files gone.
type Refreshed struct {
	Read, Dropped int
}

// Refresh brings the index up to date with the files: a row for each file
// below the sessions folder, or in the archived one, read again if the
// file has changed since its row was read (its size or its time is not
// what the row says); a row dropped if its file is gone. A file it cannot
// read is passed by, as Open passes it by.
func (x *Index) Refresh() (Refreshed, error) {
	var re Refreshed
	files, err := sessionFiles(x.dir)
	if err != nil {
		return re, err
	}
	err = x.change(func(rows map[string]Row) (bool, error) {
		changed := false
		for path, f := range files {
			id := rollout.IDFromPath(path)
			if r, ok := rows[id]; ok && r.RolloutPath == path && unchanged(r, f.info, f.compressed) {
				continue
			}
			re.Read++
			if c, err := syncRow(rows, f.path, x.dir); err == nil && c {
				changed = true
			}
		}
		for id, r := range rows {
			if _, ok := files[r.RolloutPath]; ok {
				continue
			}
			// Lesson 43: a file being swapped is not seen for a moment.
			// Not seen: gone, unless it is being swapped, or was
			// written since the walk.
			if _, _, err := rollout.Resolve(r.RolloutPath); errors.Is(err, fs.ErrNotExist) {
				delete(rows, id)
				re.Dropped++
				changed = true
			}
		}
		return changed, nil
	})
	return re, err
}

// sessionFile is a session's file found below a sessions folder: where it
// is (the .gz, if compressed), what it is like now.
type sessionFile struct {
	path       string
	info       fs.FileInfo
	compressed bool
}

// sessionFiles are the files of the sessions below dir, and in the
// archived folder beside it, by their .jsonl path, as rows name them: the
// .jsonl if it is there, else the .gz (Lesson 43). Of a session with more
// than one, only its newest (Lesson 46).
func sessionFiles(dir string) (map[string]sessionFile, error) {
	files := map[string]sessionFile{}
	err := walkSessions(dir, func(path string, d fs.DirEntry) error {
		if d.IsDir() || rollout.IDFromPath(path) == "" {
			return nil
		}
		compressed := strings.HasSuffix(path, rollout.CompressedExt)
		if compressed && exists(rollout.PlainPath(path)) {
			return nil // the .jsonl is there too: it is read (Lesson 43)
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone since
		}
		files[rollout.PlainPath(path)] = sessionFile{path, info, compressed}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A session rolled back has older files: its row is of its newest
	// (Lesson 46).
	current := rollout.Current(slices.Collect(maps.Keys(files)))
	for path := range files {
		if !slices.Contains(current, path) {
			delete(files, path)
		}
	}
	return files, nil
}

// Scan reads the rows of the sessions below dir, a sessions folder, from
// their files, with no index: every file read, each time. A list of the
// sessions without an index is that, as Codex's is without its database.
// The rows are sorted by id.
func Scan(dir string) ([]Row, error) {
	rows := map[string]Row{}
	if _, _, err := build(dir, rows); err != nil {
		return nil, err
	}
	return slices.SortedFunc(maps.Values(rows), func(a, b Row) int {
		return strings.Compare(a.ID, b.ID)
	}), nil
}

// RowOf is the row of a session whose lines are lines, kept where there
// is no file: what each line says, as Sync reads it from a file. A store
// in memory lists its sessions with it (threadstore.Memory).
func RowOf(lines []rollout.Line) Row {
	var r Row
	for _, l := range lines {
		apply(&r, l)
	}
	return r
}

// Forget drops the row of session id, whose files are gone: Delete's last
// step (Lesson 44). It reports whether there was one.
func (x *Index) Forget(id string) (bool, error) {
	had := false
	err := x.change(func(rows map[string]Row) (bool, error) {
		_, had = rows[id]
		delete(rows, id)
		return had, nil
	})
	return had, err
}
