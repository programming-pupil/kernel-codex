package rollout

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Lesson 45: a fork may point at another session's file (HistoryBase),
// which must then stay. So a session another one points at is not
// deleted (References). That alone leaves a window: a fork has read the
// file it is to point at, and not yet written its own, which says so; a
// Delete in between sees no one pointing at it, deletes it, and the fork
// is written pointing at nothing. So a fork holds the lifecycle lock
// shared from before it reads until its file is written; Delete, Archive
// and Unarchive hold it exclusively. Codex's LocalThreadStore does the
// same, its words: "Forks hold a shared lease until their child reference
// is durable; deletion, archive, and unarchive require exclusive access."
// It keeps one such lock for each thread, in the memory of its process;
// kcodex keeps one for the folder, a file locked with flock beside the
// writer locks: another process forking or deleting waits for it too.

const lifecycleFile = ".lifecycle.lock"

// lifecycleWait is how long HoldLifecycle waits: a fork holds it while it
// reads the history it takes and writes its first lines, a Delete while
// it looks through the files and removes one.
var lifecycleWait = 30 * time.Second

// LifecycleLock is the lifecycle lock of the sessions whose writer locks
// are in a folder (LockDir), held until Release.
type LifecycleLock struct {
	f *os.File
}

// HoldLifecycle takes the lifecycle lock in lockDir: shared, for a fork;
// exclusive, to delete or move a session's file. It waits for it, 30
// seconds at most.
func HoldLifecycle(lockDir string, exclusive bool) (*LifecycleLock, error) {
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(lockDir, lifecycleFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := waitFor(f, exclusive, lifecycleWait, "the lifecycle lock; "+
		"another kcodex process may be stopped while it forks, moves or deletes a session"); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &LifecycleLock{f: f}, nil
}

// Release lets go of the lock. Calling it again does nothing.
func (l *LifecycleLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Close()
	l.f = nil
}

// References are the sessions whose files point at session id's
// (HistoryBase): the files below dir, the sessions folder, and in the
// archived folder beside it, each its first line read. Copies do not
// count: they need nothing of it. Codex looks through them the same way
// before it deletes one (RolloutReferenceIndex::scan).
func References(dir, id string) ([]string, error) {
	var refs []string
	for _, pattern := range []string{
		filepath.Join(dir, "*", "*", "*", "rollout-*.jsonl"),
		filepath.Join(ArchivedDir(dir), "rollout-*.jsonl"),
	} {
		plain, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		gz, err := filepath.Glob(pattern + CompressedExt)
		if err != nil {
			return nil, err
		}
		there := make(map[string]bool, len(plain))
		for _, p := range plain {
			there[p] = true
		}
		for _, path := range append(plain, gz...) {
			if IDFromPath(path) == "" || (path != PlainPath(path) && there[PlainPath(path)]) {
				continue // not a session's; or compressed, its .jsonl there too
			}
			meta, err := ReadMeta(path)
			if err != nil {
				continue // gone since, or no session in it: it points at nothing
			}
			if b := meta.HistoryBase; b != nil && b.ThreadID == id && meta.ID != id && !slices.Contains(refs, meta.ID) {
				refs = append(refs, meta.ID)
			}
		}
	}
	return refs, nil
}
