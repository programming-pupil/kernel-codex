// Package state keeps an index of the sessions written down (package
// rollout): one row for each session's file, with what finding a session
// asks about, and what a list of them shows: its id, its file, where it
// ran, when it was last written to, its first message. Finding the
// session that ran last somewhere then reads the index, not every file.
// Lesson 42 adds it.
//
// It is kcodex's counterpart of Codex's state database (the state crate):
// its threads table, kept in SQLite. kcodex keeps it in no database: the
// Go standard library has none, and kcodex takes no dependency for one.
// The index is a single JSON file, state_1.json beside the sessions
// folder, written whole each time it changes: a new file, renamed over
// the old one, while holding a lock other kcodex processes wait for. That
// is fine for a few thousand sessions; Lesson 42 says what SQLite does
// better.
//
// The files are the truth; the index is a view of them, and must never
// get ahead of them. Each row is read from its file (Sync), up to its last
// whole line: never from what a session holds in memory, which may not be
// written yet. An index lost or damaged is built again from the files
// (Open). Codex's words: "SQLite is a rebuildable view and must never get
// ahead of canonical history" (thread-store's local/live_writer.rs).
package state

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// FileName is the index's file, beside the sessions folder: Codex's
// state_5.sqlite is beside its sessions folder too, in its home. The
// number is the format's: a kcodex that writes another format writes
// another file, and builds it from the session files, as Codex does when
// it moves to a new database file. The old one is left alone.
const FileName = "state_1.json"

// BackupSubDir is where Open moves an index it cannot read, beside the
// sessions folder: Codex's db-backups, in its home.
const BackupSubDir = "db-backups"

// Path is where the index of the sessions in sessionsDir is.
func Path(sessionsDir string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsDir)), FileName)
}

// Row is a session's row: what its file says, as far as the index has
// read it. The names are those of the columns of Codex's threads table
// (state's migrations), for what kcodex writes down.
type Row struct {
	// ID is the session's id, RolloutPath its file.
	ID          string `json:"id"`
	RolloutPath string `json:"rollout_path"`
	// CreatedAt is when the session started, as its first line says.
	// UpdatedAt is when its file was last written to, when the index last
	// read it: Codex's backfill takes the file's time the same way.
	CreatedAt string    `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Source, ModelProvider, CLIVersion and Originator are what the first
	// line says of where the session comes from (rollout.SessionMeta).
	Source        string `json:"source"`
	ModelProvider string `json:"model_provider"`
	// Cwd is where the session last ran: the working directory of the
	// last line that names one, else the first line's (rollout's
	// Saved.Cwd).
	Cwd string `json:"cwd"`
	// Title is the session's first message from the user. Codex's title
	// starts as it too.
	Title string `json:"title"`
	// Model and ReasoningEffort are the last ones a turn ran with, or the
	// session was set to.
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// TokensUsed adds up the tokens of the session's requests, those the
	// server gave: package spend has the whole account.
	TokensUsed int64  `json:"tokens_used"`
	CLIVersion string `json:"cli_version"`
	// HandedOffFrom is the session it was opened from, for a job (rollout.SessionMeta.HandedOff),
	// "" if from none. Codex's table has no such column. Lesson 109.
	HandedOffFrom string `json:"handed_off_from,omitempty"`
	Originator    string `json:"originator"`
	// Offset is how far into the file the index has read: the end of the
	// last whole line. Skipped counts the lines before it that could not
	// be read. Codex's threads table has neither: its writers hand the
	// database what they wrote, and a backfill reads a whole file. Its
	// projection of the history of each thread keeps the same offset
	// (next_byte_offset, thread-store's thread_history_materialization.rs).
	Offset  int64 `json:"offset"`
	Skipped int   `json:"skipped,omitempty"`
	// Archived: the file is in the archived folder (rollout.Archive),
	// not the sessions folder. Where the file is says it: Lesson 44.
	Archived bool `json:"archived,omitempty"`
}

// Index is the index of the sessions of a sessions folder. It is safe for
// concurrent use, and for use by several processes at once: each change
// is made holding a lock on the index (flock), which the others wait for.
type Index struct {
	dir  string // the sessions folder
	path string // the index's file
	// mu makes the changes of this process one at a time, where there is
	// no flock (lock_other.go).
	mu sync.Mutex
}

// Opened says what Open did.
type Opened struct {
	// Built: there was no index, or none Open could read. Open built it
	// from the session files: Files of them, Failed of which it could not
	// index (not a session's file, or no session in it).
	Built         bool
	Files, Failed int
	// Backup, if not "", is where Open moved the index it could not read,
	// before it built a new one: the file is kept, not removed.
	Backup string
}

// damagedError: the index's file is there, but is no index.
type damagedError struct {
	path string
	err  error
}

func (e *damagedError) Error() string {
	return fmt.Sprintf("state: %s is not an index: %v", e.path, e.err)
}

func (e *damagedError) Unwrap() error { return e.err }

// Open opens the index of the sessions in sessionsDir. If there is none,
// it builds it: it reads every session file there, as Codex's backfill
// does for a new database. If it cannot read the one there, it moves it
// into BackupSubDir and builds a new one: the session files are the
// truth, the index can be built from them again. Codex moves a database
// that its check finds corrupt the same way, with its -wal and -shm
// files, "so the app server can rebuild it from saved data"
// (app-server/src/lib.rs).
func Open(sessionsDir string) (*Index, Opened, error) {
	if sessionsDir == "" {
		return nil, Opened{}, errors.New("state: no sessions folder")
	}
	x := &Index{dir: filepath.Clean(sessionsDir), path: Path(sessionsDir)}
	var o Opened
	err := x.locked(func() error {
		_, err := x.read()
		var damaged *damagedError
		switch {
		case err == nil:
			return nil // there, and read
		case errors.As(err, &damaged):
			if o.Backup, err = x.backup(); err != nil {
				return err
			}
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		o.Built = true
		rows := map[string]Row{}
		if o.Files, o.Failed, err = build(x.dir, rows); err != nil {
			return err
		}
		return x.write(rows)
	})
	if err != nil {
		return nil, o, err
	}
	return x, o, nil
}

// Dir is the sessions folder the index is of; Path where it is.
func (x *Index) Dir() string  { return x.dir }
func (x *Index) Path() string { return x.path }

// Rows are the rows, sorted by id: as the index has them, unchecked
// against the files.
func (x *Index) Rows() ([]Row, error) {
	rows, err := x.read()
	if err != nil {
		return nil, err
	}
	return slices.SortedFunc(maps.Values(rows), func(a, b Row) int {
		return cmp.Compare(a.ID, b.ID)
	}), nil
}

// Sync brings the row of the session whose file is at path up to date
// with it: it reads what was written since the row was last brought up to
// date (project). A session calls it each time all it has written is in
// its file: as a turn starts, as it ends, as the session closes
// (rollout.Options.Written). If the row was of another file, Sync reads
// this one from its first line: this is the session's file now.
func (x *Index) Sync(path string) error {
	return x.change(func(rows map[string]Row) (bool, error) {
		return syncRow(rows, path, x.dir)
	})
}

// Repoint moves the row of session id on from its file from to its file
// to, written meanwhile under another name, read, which the caller then
// renames to: if the row is of from still. It reports whether it moved
// it: not if there is no row of id, or the row is of another file now.
// A rollback does this (Lesson 46), before the rename, read its file
// under the name it has until then (rollout.Stage): once the row names
// it, the rollback is done, and whoever finds the row's file not there
// renames it first (rollout.Settle). Codex's
// replace_rollout_path_if_current, "the only mutable cutover" of its
// revert.
func (x *Index) Repoint(id, from, to, read string) (bool, error) {
	moved := false
	err := x.change(func(rows map[string]Row) (bool, error) {
		r, ok := rows[id]
		if !ok || r.RolloutPath != rollout.PlainPath(from) {
			return false, nil
		}
		var n Row
		if err := project(&n, read, x.dir); err != nil {
			return false, err
		}
		if n.ID != id {
			return false, fmt.Errorf("state: %s is of session %q, not %s", read, n.ID, id)
		}
		n.RolloutPath = rollout.PlainPath(to)
		rows[id] = n
		moved = true
		return true, nil
	})
	return moved, err
}

// syncRow brings the row of the file at path up to date, in rows: a file
// of the sessions folder dir, or of the archived one beside it. It
// reports whether it changed anything.
func syncRow(rows map[string]Row, path, dir string) (bool, error) {
	id := rollout.IDFromPath(path)
	if id == "" {
		return false, fmt.Errorf("state: %s: not the name of a session's file", path)
	}
	old, had := rows[id]
	r := old
	if had && r.RolloutPath != rollout.PlainPath(path) {
		// Lesson 46: a row moves on to a newer file of its session, and
		// back to an older one only if the newer is gone: a Sync of an
		// older file is not the session going back.
		if rollout.Settle(r.RolloutPath) && rollout.Newer(r.RolloutPath, path) {
			return false, nil
		}
		r = Row{}
	}
	if err := project(&r, path, dir); err != nil {
		return false, err
	}
	if r.ID != id {
		return false, fmt.Errorf("state: %s is named for session %s, its first line says %q", path, id, r.ID)
	}
	if had && r == old {
		return false, nil
	}
	rows[id] = r
	return true, nil
}

// build reads the files below dir, the sessions folder, and in the
// archived folder beside it (Lesson 44), into rows: each file named as a
// session's, from its first line. A session with more than one file, one
// rolled back, has its newest read (Lesson 46): a row is of the file the
// session goes on with. It counts the files it read, and those it could
// not index.
func build(dir string, rows map[string]Row) (files, failed int, err error) {
	var paths []string
	err = walkSessions(dir, func(path string, d fs.DirEntry) error {
		if d.IsDir() || rollout.IDFromPath(path) == "" {
			return nil
		}
		if strings.HasSuffix(path, rollout.CompressedExt) && exists(rollout.PlainPath(path)) {
			return nil // the .jsonl is there too: it is read (Lesson 43)
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	for _, path := range rollout.Current(paths) {
		files++
		var r Row
		if project(&r, path, dir) != nil || r.ID != rollout.IDFromPath(path) {
			failed++ // gone since, unreadable, or no session in it
			continue
		}
		if old, ok := rows[r.ID]; !ok || r.UpdatedAt.After(old.UpdatedAt) {
			rows[r.ID] = r // in both folders: the one written to last
		}
	}
	return files, failed, nil
}

// walkSessions walks the sessions folder dir, then the archived folder
// beside it (Lesson 44): f is called for each file and folder, as
// filepath.WalkDir calls it. A folder that is not there has nothing in
// it.
func walkSessions(dir string, f func(path string, d fs.DirEntry) error) error {
	for _, root := range []string{dir, rollout.ArchivedDir(dir)} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == root && errors.Is(err, fs.ErrNotExist) {
					return filepath.SkipAll // none yet
				}
				return err
			}
			return f(path, d)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// change runs f on the rows of the index, holding its lock: no one else
// changes them meanwhile. If f reports it changed them, they are written
// back.
func (x *Index) change(f func(rows map[string]Row) (bool, error)) error {
	return x.locked(func() error {
		rows, err := x.read()
		if err != nil {
			return err
		}
		changed, err := f(rows)
		if err != nil || !changed {
			return err
		}
		return x.write(rows)
	})
}

// locked runs f holding the index's lock: the mutex for this process, and
// a flock on the lock file beside the index for the others. Without the
// flock, two processes that each read the index, change a row and write
// it back would each lose the other's row.
func (x *Index) locked(f func() error) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(x.path), 0o700); err != nil {
		return err
	}
	l, err := os.OpenFile(x.path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer l.Close() // lets go of the flock
	if err := lockFile(l); err != nil {
		return err
	}
	return f()
}

// file is what the index's file holds.
type file struct {
	Threads []Row `json:"threads"`
}

// read reads the index's rows, by id. An index that is there but cannot be
// read as one is a *damagedError.
func (x *Index) read() (map[string]Row, error) {
	b, err := os.ReadFile(x.path)
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, &damagedError{x.path, err}
	}
	rows := make(map[string]Row, len(f.Threads))
	for _, r := range f.Threads {
		if r.ID == "" || r.RolloutPath == "" {
			return nil, &damagedError{x.path, errors.New("a row with no id or no file")}
		}
		rows[r.ID] = r
	}
	return rows, nil
}

// write writes rows as the index: to a new file beside it, renamed over
// it. Whoever reads it meanwhile reads the old one or the new one, whole,
// never half of one. One row a line, sorted by id.
func (x *Index) write(rows map[string]Row) error {
	var b bytes.Buffer
	b.WriteString(`{"threads":[`)
	for i, id := range slices.Sorted(maps.Keys(rows)) {
		if i > 0 {
			b.WriteByte(',')
		}
		j, err := json.Marshal(rows[id])
		if err != nil {
			return err
		}
		b.WriteByte('\n')
		b.Write(j)
	}
	b.WriteString("\n]}\n")
	tmp, err := os.CreateTemp(filepath.Dir(x.path), ".state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing left there once renamed
	if _, err := tmp.Write(b.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), x.path)
}

// backup moves the index's file into a new folder of its own below
// BackupSubDir, and says where it is now.
func (x *Index) backup() (string, error) {
	parent := filepath.Join(filepath.Dir(x.path), BackupSubDir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, time.Now().UTC().Format("20060102T150405Z")+"-")
	if err != nil {
		return "", err
	}
	to := filepath.Join(dir, FileName)
	if err := os.Rename(x.path, to); err != nil {
		return "", err
	}
	return to, nil
}
