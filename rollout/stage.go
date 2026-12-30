package rollout

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Lesson 46: a new file of a session, written whole under a name no one
// looks for, then renamed to its own: the file a rollback leaves the
// session with. Until the rename, Find and a list that look through the
// files see only the session's files as they were; after it, the new one,
// the newest (Current). A crash before it leaves a file no one reads, its
// name not a session file's (IDFromPath ""), and the session as it was.
//
// With an index (package state), the rollback is done once the index
// names the new file, before the rename: the rename is what is left to
// do, and whoever finds it left undone does it (Settle). Codex's revert
// is done the same way, by its database's pointer: "the only mutable
// cutover".

// Staged is a file written under a name of its own, to be renamed to
// Path: Commit renames it, Discard removes it.
type Staged struct {
	// Path is where it is to be: the name New gives it.
	Path string
	// Temp is where it is until then: in the same folder, its name with
	// a dot before it and ".tmp" after, which no one looks for.
	Temp string
}

// Stage writes a new file of session meta.ID, its first line meta, then
// more, named as New would name it with opts, under Temp. No writer
// lock is taken: the caller holds the session's.
func Stage(dir string, meta SessionMeta, opts Options, more ...Item) (*Staged, error) {
	opts.LockDir, opts.Written = "", nil
	r, err := New(dir, meta, opts)
	if err != nil {
		return nil, err
	}
	s := &Staged{Path: r.path, Temp: StagedName(r.path)}
	r.path = s.Temp
	if err := errors.Join(r.Append(more...), r.Persist()); err != nil {
		_ = r.Close()
		return nil, errors.Join(err, s.Discard())
	}
	if err := r.Close(); err != nil {
		return nil, errors.Join(err, s.Discard())
	}
	return s, nil
}

// StagedName is the name a file to be at path is written under first.
func StagedName(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
}

// Commit gives the file its name: from now on it is the session's. If
// someone has done so already (Settle), that is as good.
func (s *Staged) Commit() error {
	err := os.Rename(s.Temp, s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, serr := os.Stat(s.Path); serr == nil {
			return nil
		}
	}
	return err
}

// Settle: there is a file at path, a session's file named by its .jsonl
// name, compressed or not; if there was none, but there was the one Stage
// wrote to be there, it is renamed there first. The index calls it on the
// file a row names before it takes the file to be gone: a rollback that
// moved the row on to its new file, and did not get as far as the rename,
// is done.
func Settle(path string) bool {
	if _, _, err := Stat(path); err == nil {
		return true
	}
	plain := PlainPath(path)
	if err := os.Rename(StagedName(plain), plain); err == nil {
		return true
	}
	_, _, err := Stat(path) // renamed meanwhile, by another
	return err == nil
}

// Discard removes the file, if it was not renamed.
func (s *Staged) Discard() error {
	if err := os.Remove(s.Temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
