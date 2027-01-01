package rollout

import (
	"errors"
	"fmt"
	"io/fs"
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
	defer letGo(c)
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
		letGo(f)
		if err == nil {
			err = fmt.Errorf("thread %s %w", id, ErrLocked)
		}
		return nil, err
	}
	return &WriterLock{dir: dir, path: path, f: f}, nil
}

// letGo lets go of the lock on f, if it has one, and closes it. To close it is not enough: a
// process that is being started just now has a copy of every open file until it runs its
// program, and the lock lasts as long as any copy. A session closed while a command
// began elsewhere had "an active writer" still, when it was resumed at once.
func letGo(f *os.File) {
	unlock(f)
	_ = f.Close()
}

// waitShared takes the coordination lock shared, trying every 50ms, for
// coordinationWait at most.
func waitShared(c *os.File) error { return waitLock(c, false) }

// waitLock takes the coordination lock, shared or exclusive, trying every
// 50ms, for coordinationWait at most.
func waitLock(c *os.File, exclusive bool) error {
	return waitFor(c, exclusive, coordinationWait, "the writer coordination lock; "+
		"another kcodex process may be stopped while it takes a lock")
}

// waitFor takes a lock on f, shared or exclusive, trying every 50ms, for
// wait at most; then it gives up, waiting for what.
func waitFor(f *os.File, exclusive bool, wait time.Duration, what string) error {
	deadline := time.Now().Add(wait)
	for {
		ok, err := tryLock(f, exclusive)
		if err != nil || ok {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("rollout: timed out waiting for " + what)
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
		letGo(f)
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
		letGo(f)
		return
	}
	defer letGo(c)
	if ok, _ := tryLock(c, true); !ok {
		letGo(f) // the file stays
		return
	}
	letGo(f)
	_ = os.Remove(l.path)
}

// holdWriters holds off the writers of the sessions whose locks are in
// dir (LockDir), if no writer holds session id's lock: it takes the
// coordination lock exclusively, so that no one can take a session's lock
// meanwhile (Lock takes it shared first), then checks that no one holds
// id's. ok is false if one does: release is nil. Else release lets the
// writers in again. Compress holds them off while it swaps a file for its
// compressed copy (Lesson 43). Codex's try_acquire_for_publication: "Holds
// coordination through publication after probing that the thread is
// idle. Every writer takes coordination before opening its thread lock,
// so the probe itself can be released."
func holdWriters(dir, id string) (release func(), ok bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	c, err := os.OpenFile(filepath.Join(dir, coordinationFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := waitLock(c, true); err != nil {
		letGo(c)
		return nil, false, err
	}
	f, err := os.OpenFile(filepath.Join(dir, id+".lock"), os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return func() { letGo(c) }, true, nil // no one has it: no file
	}
	if err != nil {
		letGo(c)
		return nil, false, err
	}
	free, err := tryLock(f, true)
	letGo(f) // the coordination lock keeps writers out
	if err != nil || !free {
		letGo(c)
		return nil, false, err
	}
	return func() { letGo(c) }, true, nil
}
