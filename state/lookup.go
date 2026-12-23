package state

import (
	"errors"
	"io/fs"
	"os"
	"slices"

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
func (x *Index) Find(id string) (string, error) {
	rows, err := x.read()
	r, had := rows[id]
	if err == nil && had && sameSession(r.RolloutPath, id) {
		return r.RolloutPath, nil
	}
	path, err := rollout.Find(x.dir, id)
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
// as the index has them, each read up to date with its file first: where
// a session ran last is what its file says now. The first that fits is
// it; the files of the rows after it are not read. A row whose file is
// gone is dropped. Only if no row fits is the folder searched, every file
// read as without an index, and the one found indexed. Codex's exec resume
// --last the same: "A usable SQLite candidate is authoritative. Scanning
// is reserved for a complete miss" (exec/src/lib.rs).
func (x *Index) Latest(cwd, provider string) (string, error) {
	rows, err := x.Rows()
	if err == nil {
		slices.SortStableFunc(rows, func(a, b Row) int {
			return b.UpdatedAt.Compare(a.UpdatedAt) // newest first
		})
		for _, r := range rows {
			if provider != "" && r.ModelProvider != provider {
				continue // the first line says the provider: no need to read on
			}
			r, ok := x.check(r)
			if ok && (cwd == "" || r.Cwd == cwd) {
				return r.RolloutPath, nil
			}
		}
	}
	path, err := rollout.Latest(x.dir, cwd, provider)
	if err == nil && path != "" {
		_ = x.Sync(path)
	}
	return path, err
}

// check reads row r up to date with its file, and says whether it is
// still a row of that session: its file is there, and its first line is
// of the session. If so, and the file has more than the row, the index is
// brought up to date too (Sync). If the file is gone, the row is dropped.
func (x *Index) check(r Row) (Row, bool) {
	n := r
	err := project(&n, r.RolloutPath)
	if errors.Is(err, fs.ErrNotExist) {
		_ = x.drop(r.ID, r.RolloutPath)
		return r, false
	}
	if err != nil || n.ID != r.ID {
		return r, false // another session's now, or unreadable: Codex passes it by too
	}
	if n != r {
		_ = x.Sync(r.RolloutPath)
	}
	return n, true
}

// drop drops the row of session id, if it still names path, and there
// is still no file there.
func (x *Index) drop(id, path string) error {
	return x.change(func(rows map[string]Row) (bool, error) {
		if r, ok := rows[id]; !ok || r.RolloutPath != path {
			return false, nil
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		delete(rows, id)
		return true, nil
	})
}

// sameSession: the file at path is there, and its first line is of
// session id.
func sameSession(path, id string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return firstID(f) == id
}
