package threadstore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
)

// Local keeps sessions on this machine: each in its file under a sessions
// folder, as Lessons 38–42 wrote them (rollout), with their writer locks
// beside it (Lesson 39), and the index of the sessions, if it is given
// one (Lesson 42), brought up to date as each writes. Codex's
// LocalThreadStore keeps them the same way: "persists history through
// codex-rollout JSONL files and persists queryable metadata through the
// SQLite state database when available".
type Local struct {
	dir   string
	locks string
	index *state.Index
	now   func() time.Time
}

// LocalOptions are a Local's settings.
type LocalOptions struct {
	// Index, if set, is the index of the sessions in the folder
	// (state.Open): each session brings its row up to date as all it
	// wrote is in its file, and Resume and Load find the file through
	// it. nil: they look through the folder.
	Index *state.Index
	// Now tells the time of each line, and of a new file's name. nil:
	// time.Now.
	Now func() time.Time
}

// NewLocal is the store of the sessions in dir: the sessions folder of a
// kcodex home, say. Nothing is made yet: a session makes its folders as
// it writes its first line.
func NewLocal(dir string, o LocalOptions) (*Local, error) {
	if dir == "" {
		return nil, errors.New("threadstore: no folder for the sessions")
	}
	dir = filepath.Clean(dir)
	if o.Index != nil && o.Index.Dir() != dir {
		return nil, fmt.Errorf("threadstore: the index is of %s, not of %s", o.Index.Dir(), dir)
	}
	return &Local{dir: dir, locks: rollout.LockDir(dir), index: o.Index, now: o.Now}, nil
}

// Dir is the sessions folder.
func (l *Local) Dir() string { return l.dir }

// Create is the writer of a new session: a rollout.Recorder, its file in
// a folder for the day, made as it persists.
func (l *Local) Create(meta rollout.SessionMeta) (Thread, error) {
	rec, err := rollout.New(l.dir, meta, l.options())
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// Resume opens session id's file: its writer lock first, then the file,
// read back (rollout.OpenHistory: a fork's, the history it points at
// first, Lesson 45), then the Recorder that writes on at its end, which
// holds the lock until it closes.
func (l *Local) Resume(id string) (*rollout.Saved, Thread, error) {
	path, err := l.find(id)
	if err != nil {
		return nil, nil, err
	}
	saved, err := rollout.OpenHistory(path, l.locks, l.dir)
	if err != nil {
		return nil, nil, err
	}
	rec, err := rollout.Resume(saved, l.options())
	if err != nil {
		saved.Release()
		return nil, nil, err
	}
	return saved, rec, nil
}

// Load reads session id's file back, every line, and a fork's history
// it points at first (rollout.LoadHistory, Lesson 45). It takes no lock:
// a writer may be adding lines meanwhile, and Load reads those written
// by then, whole.
func (l *Local) Load(id string) (*rollout.Saved, error) {
	path, err := l.find(id)
	if err != nil {
		return nil, err
	}
	return rollout.LoadHistory(path, l.dir)
}

// List lists the sessions in the folder: from the index, brought up to
// date with the files first (state's Refresh), if it has one; else from
// the files, each read (state.Scan).
func (l *Local) List(p ListParams) (*ThreadPage, error) {
	rows, err := l.rows()
	if err != nil {
		return nil, err
	}
	names, err := rollout.Names(l.dir)
	if err != nil {
		return nil, err
	}
	return PageThreads(infos(rows, names), p)
}

// SetName names session id name: a line at the end of the names file
// beside the folder (rollout.AppendName), as Codex writes its
// session_index.jsonl.
func (l *Local) SetName(id, name string) error {
	name = rollout.NormalizeName(name)
	if name == "" {
		return errNoName
	}
	if _, err := l.find(id); err != nil {
		return err
	}
	return rollout.AppendName(l.dir, id, name, l.clock())
}

// Archive moves session id's file out of the sessions folder, into the
// archived folder beside it (rollout.Move), holding its writer lock: no
// one writes it meanwhile. Then the index is told where it is; if it
// cannot be, the file is moved back. Codex's archive_thread does the
// same, its database's mark_archived last.
func (l *Local) Archive(id string) error {
	life, err := rollout.HoldLifecycle(l.locks, true) // no fork reads it meanwhile (Lesson 45)
	if err != nil {
		return err
	}
	defer life.Release()
	lock, err := rollout.Lock(l.locks, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	path, err := l.find(id)
	if err != nil {
		return err
	}
	moved, undo, err := rollout.Move(path, rollout.ArchivedDir(l.dir))
	if err != nil {
		return fmt.Errorf("threadstore: archive %s: %w", id, err)
	}
	return l.moved(id, "archive", moved, undo)
}

// Unarchive moves archived session id's file back into the folder of its
// day, by its name (rollout.DayDir), and sets its time to now: it was
// just written to, for a list by UpdatedAt. Then the index is told; if
// it cannot be, the file goes back. Codex's unarchive_thread.
func (l *Local) Unarchive(id string) error {
	life, err := rollout.HoldLifecycle(l.locks, true) // Lesson 45
	if err != nil {
		return err
	}
	defer life.Release()
	lock, err := rollout.Lock(l.locks, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	var path string
	if l.index != nil {
		path, err = l.index.FindArchived(id)
	} else {
		path, err = rollout.FindArchived(l.dir, id)
	}
	if err != nil {
		return err
	}
	if path == "" {
		return fmt.Errorf("%w: no archived session %s", ErrNotFound, id)
	}
	day, err := rollout.DayDir(l.dir, path)
	if err != nil {
		return err
	}
	moved, undo, err := rollout.Move(path, day)
	if err != nil {
		return fmt.Errorf("threadstore: unarchive %s: %w", id, err)
	}
	now := l.clock()
	file, _, err := rollout.Resolve(moved)
	if err == nil {
		err = os.Chtimes(file, now, now)
	}
	if err != nil {
		return undone(fmt.Errorf("threadstore: unarchive %s: %w", id, err), undo)
	}
	return l.moved(id, "unarchive", moved, undo)
}

// Delete removes session id, holding its writer lock, in Codex's order
// (delete_thread):
//
//  1. what is kept of it elsewhere, which may fail: here, the note of a
//     turn it suspended (Lesson 40). Before anything else, so that if it
//     fails, all is still there, and Delete can be tried again;
//  2. its files, .jsonl and .gz, in the sessions folder and in the
//     archived one: from now on it is no session;
//  3. its names;
//  4. its row, last: Codex's "Retain the complete retry graph until
//     every rollout has been removed".
//
// Stopped after any step, a crash say, the session is either all there,
// its name too, or listed no more, what is left of it removed by Delete
// again. In the other order, its name gone first, it would be listed
// again with no name: what makes it a session is its file.
//
// A session a fork points at is not deleted (ErrReferenced): the fork's
// history starts in its file (Lesson 45). Delete the fork first. Delete
// holds the lifecycle lock exclusively, before the writer lock, as Codex
// takes them, so that no fork is being made meanwhile that would point at
// it; then it looks through the files for one that does.
func (l *Local) Delete(id string) error {
	life, err := rollout.HoldLifecycle(l.locks, true)
	if err != nil {
		return err
	}
	defer life.Release()
	lock, err := rollout.Lock(l.locks, id)
	if err != nil {
		return err
	}
	defer lock.Release()
	refs, err := rollout.References(l.dir, id)
	if err != nil {
		return fmt.Errorf("threadstore: delete %s: %w", id, err)
	}
	if len(refs) > 0 {
		return fmt.Errorf("threadstore: cannot delete thread %s: %w: %s", id, ErrReferenced, strings.Join(refs, ", "))
	}
	var files []string
	for _, find := range []func(dir, id string) (string, error){rollout.Find, rollout.FindArchived} {
		path, err := find(l.dir, id)
		if err != nil {
			return err
		}
		if path != "" {
			files = append(files, path)
		}
	}
	if _, _, err := rollout.TakeSuspended(rollout.SuspendedDir(l.dir), id); err != nil {
		return fmt.Errorf("threadstore: delete %s: %w", id, err)
	}
	if err := deleteStep("cleanup"); err != nil {
		return err
	}
	for _, path := range files {
		for _, f := range []string{path, path + rollout.CompressedExt} {
			if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("threadstore: delete %s: %w", id, err)
			}
		}
	}
	if err := deleteStep("files"); err != nil {
		return err
	}
	if err := rollout.RemoveNames(l.dir, id); err != nil {
		return fmt.Errorf("threadstore: delete %s: the names: %w", id, err)
	}
	if err := deleteStep("names"); err != nil {
		return err
	}
	had := false
	if l.index != nil {
		if had, err = l.index.Forget(id); err != nil {
			return fmt.Errorf("threadstore: delete %s: the index: %w", id, err)
		}
	}
	if len(files) == 0 && !had {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return nil
}

// deleteStep is called after each step of Delete, by its name: an error
// stops Delete there, as a crash would. A test sets it.
var deleteStep = func(string) error { return nil }

// moved tells the index, if there is one, that session id's file is at
// path now; if it cannot, undo moves the file back.
func (l *Local) moved(id, what, path string, undo func() error) error {
	if l.index == nil {
		return nil
	}
	if err := l.index.Sync(path); err != nil {
		return undone(fmt.Errorf("threadstore: %s %s: the index: %w", what, id, err), undo)
	}
	return nil
}

// undone is err, once undo is done; and undo's error too, if it fails.
func undone(err error, undo func() error) error {
	if uerr := undo(); uerr != nil {
		return fmt.Errorf("%w; moving the file back: %w", err, uerr)
	}
	return err
}

// clock is the time now, by l.now if set.
func (l *Local) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// rows are the rows of the sessions in the folder, as List reads them.
func (l *Local) rows() ([]state.Row, error) {
	if l.index == nil {
		return state.Scan(l.dir)
	}
	if _, err := l.index.Refresh(); err != nil {
		return nil, err
	}
	return l.index.Rows()
}

// find is the file of session id: the index's, if there is one (the file
// checked, the index put right if it is wrong), else the one a search of
// the folder finds. ErrNotFound if there is none.
func (l *Local) find(id string) (string, error) {
	if !ids.Valid(id) {
		return "", fmt.Errorf("threadstore: %q is no session id", id)
	}
	var path string
	var err error
	if l.index != nil {
		path, err = l.index.Find(id)
	} else {
		path, err = rollout.Find(l.dir, id)
	}
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return path, nil
}

// options are the Recorder's: the writer locks beside the folder, the
// index told of each write.
func (l *Local) options() rollout.Options {
	o := rollout.Options{Now: l.now, LockDir: l.locks}
	if l.index != nil {
		// A Sync that fails is let go: the file is whole, and the next
		// Sync reads what this one did not (Lesson 42).
		o.Written = func(path string) { _ = l.index.Sync(path) }
	}
	return o
}
