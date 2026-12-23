package rollout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
)

// Lesson 39: one writer for each session, across processes. Two kcodex
// that write the same file at once each number their lines from what
// they read: their lines interleave, the numbers repeat, and what either
// reads back is no longer the conversation it had. So whoever writes a
// session's file holds its writer lock: a new session from its first
// write (Persist), a session resumed from before its file is read back
// (Open). Another process that asks for it while it is held is refused at
// once, with ErrLocked: Codex refuses the same way, "thread … already has
// an active writer" (rollout/src/writer_lock.rs, thread-store's
// local/mod.rs).
//
// The lock is the kernel's: flock on a file of its own, <id>.lock, in a
// folder beside the sessions folder. A process that dies, kill -9 and
// all, lets go of it with its files: no lock outlives its process, and a
// session it left behind can be resumed at once.
//
// The lock files are removed when they are let go of, so that they do
// not pile up, one for each session there ever was. That needs care: a
// process that has opened a lock file and is about to lock it must not
// see it removed in between, or it would lock a file no one else can
// open, and two processes would each hold "the" lock. So a second lock,
// on .coordination.lock in the same folder, is held shared by whoever
// takes a session's lock, and only for that moment; a lock file is
// removed only by whoever holds it exclusively. Codex does the same
// (WriterLockCoordinator).

// LockSubDir is the folder of the writer locks in the kcodex home, next
// to SubDir: Codex's thread-writer-locks.
const LockSubDir = "thread-writer-locks"

// LockDir is where the writer locks of the sessions in dir, the sessions
// folder of a kcodex home, go: beside it, in the home.
func LockDir(sessionsDir string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsDir)), LockSubDir)
}

const coordinationFile = ".coordination.lock"

// coordinationWait is how long Lock waits for the coordination lock,
// which another process holds only while it takes a lock, or sweeps. A
// process stopped in the middle (^Z, a debugger) holds it as long as it
// is stopped. Codex waits 30 seconds too, trying every 50ms.
var coordinationWait = 30 * time.Second

// ErrLocked: another writer holds the session's lock, in this process or
// another one.
var ErrLocked = errors.New("already has an active writer")

// WriterLock is a session's writer lock, held until Release.
type WriterLock struct {
	dir  string
	path string
	f    *os.File
}

// swept holds the folders this process has swept: each once, at its first
// Lock there. Codex sweeps once per process too (cleanup_attempted).
var swept sync.Map

// Lock takes the writer lock of session id, in dir (LockDir): at once, or
// not at all. Held by another writer, it returns ErrLocked. The first
// Lock of a process in dir removes the lock files no one holds, left by
// a process that died before it could remove its own.
func Lock(dir, id string) (*WriterLock, error) {
	if !ids.Valid(id) {
		return nil, fmt.Errorf("rollout: %q is no session id", id)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c, err := os.OpenFile(filepath.Join(dir, coordinationFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer c.Close() // lets go of the coordination lock
	exclusive := false
	if _, done := swept.LoadOrStore(dir, true); !done {
		// The first Lock here: sweep, if no one else is in the middle
		// of something. Never wait for that: the next process sweeps.
		if exclusive, err = tryLock(c, true); err != nil {
			return nil, err
		}
		if exclusive {
			sweep(dir)
		}
	}
	if !exclusive {
		if err := waitShared(c); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, id+".lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("rollout: open the writer lock %s: %w", path, err)
	}
	ok, err := tryLock(f, true)
	if err != nil || !ok {
		_ = f.Close()
		if err == nil {
			err = fmt.Errorf("thread %s %w", id, ErrLocked)
		}
		return nil, err
	}
	return &WriterLock{dir: dir, path: path, f: f}, nil
}

// waitShared takes the coordination lock shared, trying every 50ms, for
// coordinationWait at most.
func waitShared(c *os.File) error {
	deadline := time.Now().Add(coordinationWait)
	for {
		ok, err := tryLock(c, false)
		if err != nil || ok {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("rollout: timed out waiting for the writer coordination lock; " +
				"another kcodex process may be stopped while it takes a lock")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// sweep removes the lock files in dir no one holds. The caller holds the
// coordination lock, exclusively: no one is between opening a lock file
// and locking it.
func sweep(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".lock")
		if !ok || !ids.Valid(id) {
			continue // .coordination.lock, or not ours
		}
		path := filepath.Join(dir, e.Name())
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		if ok, _ := tryLock(f, true); ok {
			_ = os.Remove(path) // still locked: no one can be between opening and locking it
		}
		_ = f.Close()
	}
}

// Release lets go of the lock, and removes its file if no one is taking
// a lock in the folder right now; if someone is, the file stays, for the
// next writer or the next sweep. Calling it again does nothing.
func (l *WriterLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	f := l.f
	l.f = nil
	c, err := os.OpenFile(filepath.Join(l.dir, coordinationFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		_ = f.Close()
		return
	}
	defer c.Close()
	if ok, _ := tryLock(c, true); !ok {
		_ = f.Close() // lets go; the file stays
		return
	}
	_ = f.Close()
	_ = os.Remove(l.path)
}
