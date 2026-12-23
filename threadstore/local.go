package threadstore

import (
	"errors"
	"fmt"
	"path/filepath"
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
// read back (rollout.Open), then the Recorder that writes on at its end,
// which holds the lock until it closes.
func (l *Local) Resume(id string) (*rollout.Saved, Thread, error) {
	path, err := l.find(id)
	if err != nil {
		return nil, nil, err
	}
	saved, err := rollout.Open(path, l.locks)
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

// Load reads session id's file back, every line (rollout.Load). It takes
// no lock: a writer may be adding lines meanwhile, and Load reads those
// written by then, whole.
func (l *Local) Load(id string) (*rollout.Saved, error) {
	path, err := l.find(id)
	if err != nil {
		return nil, err
	}
	return rollout.Load(path)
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
