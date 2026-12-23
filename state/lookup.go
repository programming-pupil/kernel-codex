package state

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// The index and the files may not agree: a file moved, removed, or
// written to by a kcodex that does not keep the index (one from before
// Lesson 42, or a program that gives kcodex.Config no Index). What the
// answer is about, the file says: Find and Latest check the rows they
// answer with against the files. The index only spares them reading the
// files they need not: it is trusted to say which sessions there are, and
// which were written to last, until it says nothing that fits. Then the
// folder is searched, as without an index, and the index put right from
// what is found: a "read repair", in Codex's words. A repair that cannot
// be written is let go: the answer is the file's anyway.

// Find is the file of session id: the one its row names, if that file is
// there and its first line is of this session. Else the sessions folder
// is searched (rollout.Find), and the row put right: read from the file
// found, or dropped if there is none. "" if there is none. Codex finds a
// thread's file the same way: from its database, the file checked, else a
// search of the folder, then read_repair_rollout_path (rollout's list.rs).
//
// An archived session (Lesson 44) has none: its file is out of the
// sessions folder, to be found by FindArchived.
func (x *Index) Find(id string) (string, error) {
	rows, err := x.read()
	r, had := rows[id]
	if err == nil && had && rollout.Settle(r.RolloutPath) && sameSession(r.RolloutPath, id) {
		if r.Archived {
			return "", nil
		}
		return r.RolloutPath, nil
	}
	return x.search(id, r, had, rollout.Find)
}

// FindArchived is Find, for an archived session: the file of session id
// in the archived folder, by its row, else by a search of the folder
// (rollout.FindArchived). "" if there is none.
func (x *Index) FindArchived(id string) (string, error) {
	rows, err := x.read()
	r, had := rows[id]
	if err == nil && had && sameSession(r.RolloutPath, id) {
		if !r.Archived {
			return "", nil
		}
		return r.RolloutPath, nil
	}
	return x.search(id, r, had, rollout.FindArchived)
}

// search is Find's search of the folder, with find, its row r put right.
func (x *Index) search(id string, r Row, had bool, find func(dir, id string) (string, error)) (string, error) {
	path, err := find(x.dir, id)
	if err != nil {
		return "", err
	}
	switch {
	case path != "":
		_ = x.Sync(path)
	case had:
		_ = x.drop(id, r.RolloutPath)
	}
	return path, nil
}

// Latest is what rollout.Latest is, from the index: the file of the
// session written to last that last ran in cwd, if cwd is not "", and
// asked provider, if provider is not "". The rows are tried newest first,
// as the index has them. A row is taken as its file is now if the file
// has the size and the time it had when the row was read from it: git's
// index tells a file it need not read again the same way. Else what was
// written since is read first (fresh). The first row that fits is it,
// once its file's first line says it is the session's. Only if none fits
// is the folder searched, as rollout.Latest does, but for the files the
// index has read as they are now (scan). Codex's exec resume --last the
// same: "A usable SQLite candidate is authoritative. Scanning is reserved
// for a complete miss" (exec/src/lib.rs).
func (x *Index) Latest(cwd, provider string) (string, error) {
	rows, err := x.Rows()
	if err != nil {
		rows = nil // none to go by: the files alone
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		return b.UpdatedAt.Compare(a.UpdatedAt) // newest first
	})
	for i, r := range rows {
		if r.Archived || (provider != "" && r.ModelProvider != provider) {
			continue // the first line says the provider, the folder archived: no need to look further
		}
		r, ok := x.fresh(r)
		rows[i] = r
		if ok && (cwd == "" || r.Cwd == cwd) && sameSession(r.RolloutPath, r.ID) {
			return r.RolloutPath, nil
		}
	}
	return x.scan(rows, cwd, provider)
}

// fresh is row r as its file is now: as it is, if the file has the size
// and the time it had when r was read from it; else with what was written
// since read too (project), and the index brought up to date (Sync). ok
// false: the file is gone, and so is its row; or it is not the session's
// any more.
func (x *Index) fresh(r Row) (Row, bool) {
	// A rollback's rename left undone is done first (Lesson 46).
	rollout.Settle(r.RolloutPath)
	info, compressed, err := rollout.Stat(r.RolloutPath) // either file (Lesson 43)
	if errors.Is(err, fs.ErrNotExist) {
		_ = x.drop(r.ID, r.RolloutPath)
		return r, false
	}
	if err != nil {
		return r, false
	}
	if unchanged(r, info, compressed) {
		return r, true
	}
	n := r
	if err := project(&n, r.RolloutPath, x.dir); err != nil || n.ID != r.ID {
		return r, false // another session's now, or unreadable: Codex passes it by too
	}
	_ = x.Sync(r.RolloutPath)
	return n, true
}

// unchanged: the file r was read from has the size and the time it had
// then. A line not yet ended at its end leaves r.Offset short of its size:
// read again, each time, until it ends. A compressed file has the time of
// the file it replaced, and is never written to: its time is enough
// (Lesson 43).
func unchanged(r Row, info fs.FileInfo, compressed bool) bool {
	return (compressed || info.Size() == r.Offset) && info.ModTime().UTC().Equal(r.UpdatedAt)
}

// scan is Latest when no row of rows fits: rollout.Latest, the files of
// the folder tried newest first, but without reading those rows says are
// unchanged: they fit nothing. Those it reads, it indexes: they were
// written by a kcodex that does not keep the index, or changed behind its
// back.
func (x *Index) scan(rows []Row, cwd, provider string) (string, error) {
	known := make(map[string]Row, len(rows)) // by the .jsonl name
	for _, r := range rows {
		known[r.RolloutPath] = r
	}
	type file struct {
		path string
		info fs.FileInfo
	}
	var files []file
	err := filepath.WalkDir(x.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == x.dir && errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll // no sessions yet
			}
			return err
		}
		if d.IsDir() || rollout.IDFromPath(path) == "" {
			return nil
		}
		compressed := strings.HasSuffix(path, rollout.CompressedExt)
		if compressed && exists(rollout.PlainPath(path)) {
			return nil // the .jsonl is there too: it is read first (Lesson 43)
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone since
		}
		if r, ok := known[rollout.PlainPath(path)]; !ok || !unchanged(r, info, compressed) {
			files = append(files, file{path, info})
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	// Only the newest file of each session is one to go on with: the
	// others are older files of a session rolled back (Lesson 46). Those
	// the index read as they are now are no files here: their rows were
	// tried.
	plain := make([]string, len(files))
	for i, f := range files {
		plain[i] = rollout.PlainPath(f.path)
	}
	current := rollout.Current(append(slices.Collect(maps.Keys(known)), plain...))
	files = slices.DeleteFunc(files, func(f file) bool { return !slices.Contains(current, rollout.PlainPath(f.path)) })
	slices.SortStableFunc(files, func(a, b file) int {
		return b.info.ModTime().Compare(a.info.ModTime()) // newest first
	})
	var read []string
	found := ""
	for _, f := range files {
		var r Row
		if project(&r, f.path, x.dir) != nil || r.ID != rollout.IDFromPath(f.path) {
			continue // not a session to go on with
		}
		read = append(read, f.path)
		if (cwd == "" || r.Cwd == cwd) && (provider == "" || r.ModelProvider == provider) {
			found = r.RolloutPath
			break
		}
	}
	if len(read) > 0 {
		_ = x.change(func(rows map[string]Row) (bool, error) {
			changed := false
			for _, path := range read {
				c, err := syncRow(rows, path, x.dir)
				changed = changed || (err == nil && c)
			}
			return changed, nil
		})
	}
	return found, nil
}

// drop drops the row of session id, if it still names path, and there
// is still no file there.
func (x *Index) drop(id, path string) error {
	return x.change(func(rows map[string]Row) (bool, error) {
		if r, ok := rows[id]; !ok || r.RolloutPath != path {
			return false, nil
		}
		// Neither file: looked for again, a file being swapped is found
		// (Lesson 43).
		if _, _, err := rollout.Resolve(path); !errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		delete(rows, id)
		return true, nil
	})
}

// sameSession: the file at path is there, and its first line is of
// session id.
func sameSession(path, id string) bool {
	f, err := rollout.OpenRead(path) // compressed or not (Lesson 43)
	if err != nil {
		return false
	}
	defer f.Close()
	return lineID(f) == id
}

// exists: there is a file at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
