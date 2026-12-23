package rollout

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Lesson 39: a file written down is read back, and written on. Load reads
// every line of a file; Resume makes the Recorder that writes on at its
// end, numbering on from its last line. Find and Latest say which file to
// read: the one of a session id, the one most recently written to.

// Saved is a session's file as Load read it back.
type Saved struct {
	// Path is where the file is.
	Path string
	// Meta is what its first session_meta line says: whose session it
	// is. A file can have more: a session forked from another copies
	// the other's lines, its session_meta too (Lesson 45). The first is
	// the file's own, as in Codex (load_rollout_items).
	Meta SessionMeta
	// Lines are the lines read, the first one too, in the order of the
	// file. Read with LoadHistory, a forked session's start with those of
	// the file it was forked from, up to where it was (Meta.HistoryBase):
	// the first Inherited lines (Lesson 45).
	Lines     []Line
	Inherited int
	// Skipped counts the lines that could not be read: not JSON, or not
	// a line of a file (no type, no payload). Half a line a write left
	// is one.
	Skipped int
	// lock is the session's writer lock, if Open took it: Resume hands
	// it to the Recorder, Release lets go of it.
	lock *WriterLock
	seen bool // read found a line, good or not
}

// ErrEmpty: the file has no line at all. Codex's words: "empty session
// file".
var ErrEmpty = errors.New("rollout: empty session file")

// Load reads the file at path back: every line, in order. A line that
// cannot be read is skipped, and counted: one bad line must not lose the
// whole session. Codex skips them the same way, and only logs them
// (load_rollout_items). A file with no line at all is an error (ErrEmpty),
// and so is one with no session_meta: there is no session in it to go on
// with.
//
// The file may be compressed (Lesson 43): path its .jsonl name, or its
// .jsonl.gz, Load reads whichever is there, and the Saved's Path is the
// .jsonl name, where a Recorder writes on.
func Load(path string) (*Saved, error) {
	f, err := OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := &Saved{Path: PlainPath(path)}
	if _, err := s.read(f, IDFromPath(path)); err != nil {
		return nil, err
	}
	if err := s.check(path); err != nil {
		return nil, err
	}
	return s, nil
}

// read reads the lines of r, a file of session file, into s, each with
// where it ends; and its first session_meta into s.Meta. It returns how
// many bytes it read: up to the end of the last line, whole or not.
func (s *Saved) read(r io.Reader, file string) (uint64, error) {
	var meta bool
	var off uint64
	br := bufio.NewReader(r)
	for {
		b, err := br.ReadBytes('\n')
		off += uint64(len(b))
		if len(bytes.TrimSpace(b)) > 0 {
			s.seen = true
			var l Line
			if json.Unmarshal(b, &l) != nil || l.Type == "" || len(l.Payload) == 0 {
				s.Skipped++
			} else {
				if !meta && l.Type == SessionMetaLine && json.Unmarshal(l.Payload, &s.Meta) == nil {
					meta = true
				}
				l.File, l.End = file, off
				s.Lines = append(s.Lines, l)
			}
		}
		if errors.Is(err, io.EOF) {
			return off, nil
		}
		if err != nil {
			return off, err
		}
	}
}

// check says whether s, read from path, is a session's file: it has a
// line, and a session_meta.
func (s *Saved) check(path string) error {
	if !s.seen {
		return fmt.Errorf("%w: %s", ErrEmpty, path)
	}
	if s.Meta.ID == "" {
		return fmt.Errorf("rollout: %s: no session_meta line: no session to go on with", path)
	}
	return nil
}

// Open takes the writer lock of the session whose file is at path, in
// lockDir (LockDir), then reads the file back (Load): what it reads, no
// one else writes while it holds the lock. Held by another writer, it
// returns ErrLocked, and reads nothing. The lock is the Saved's: Resume
// hands it to the Recorder, which lets go of it as it closes; Release
// lets go of it if no Recorder is made. lockDir "": no lock, Load alone.
// Codex takes the lock before it reads the file the same way
// (thread-store's local/live_writer.rs: resume_thread).
func Open(path, lockDir string) (*Saved, error) {
	id := IDFromPath(path)
	if id == "" {
		return nil, fmt.Errorf("rollout: %s: not the name of a session's file", path)
	}
	var lock *WriterLock
	if lockDir != "" {
		var err error
		if lock, err = Lock(lockDir, id); err != nil {
			return nil, err
		}
	}
	s, err := Load(path)
	if err == nil && s.Meta.ID != id {
		err = fmt.Errorf("rollout: %s is named for session %s, its first line says %s", path, id, s.Meta.ID)
	}
	if err != nil {
		lock.Release()
		return nil, err
	}
	s.lock = lock
	return s, nil
}

// Release lets go of the session's writer lock, if Open took it and no
// Recorder took it over (Resume). Calling it again does nothing.
func (s *Saved) Release() {
	s.lock.Release()
	s.lock = nil
}

// Resume makes the Recorder that writes on at the end of saved's file:
// the file is there, the first line written, so each Append writes before
// it returns, as after Persist. Its lines are numbered on from the last
// one Load read: a half line at the end, which Load skipped, gets no
// number, and the first write ends it with a newline (open). The Recorder
// takes over the writer lock Open took, and lets go of it as it closes;
// without one, it takes it in opts.LockDir, if set, at its first write.
// Codex opens a file to write on the same way
// (RolloutRecorderParams::Resume); it finds the last ordinal from the end
// of the file instead (ordinal.rs), as it may not have read the rest.
func Resume(saved *Saved, opts Options) (*Recorder, error) {
	if saved == nil || saved.Path == "" {
		return nil, errors.New("rollout: no file to write on")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	var next uint64
	if n := len(saved.Lines); n > 0 {
		next = saved.Lines[n-1].Ordinal + 1
	}
	r := &Recorder{path: saved.Path, now: now, want: true, next: next,
		id: saved.Meta.ID, lockDir: opts.LockDir, lock: saved.lock, written: opts.Written}
	saved.lock = nil // the Recorder's now
	return r, nil
}

// Cwd is where the session last ran: the working directory of the last
// line that names one, a turn_context or a thread_settings_applied, else
// its session_meta's. Codex resumes a session there (exec/src/lib.rs, the
// thread's history_cwd).
func (s *Saved) Cwd() string {
	return lastCwd(s.Lines, s.Meta.Cwd)
}

// lastCwd is the working directory the last line of lines that names one
// names, else cwd.
func lastCwd(lines []Line, cwd string) string {
	for _, l := range slices.Backward(lines) {
		if c := lineCwd(l); c != "" {
			return c
		}
	}
	return cwd
}

// lineCwd is the working directory a line names: the cwd of a
// turn_context, or of the settings of a thread_settings_applied; "" for
// any other line.
func lineCwd(l Line) string {
	switch l.Type {
	case TurnContextLine:
		var c struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(l.Payload, &c) == nil {
			return c.Cwd
		}
	case EventMsgLine:
		var e struct {
			Type     string `json:"type"`
			Settings struct {
				Cwd string `json:"cwd"`
			} `json:"thread_settings"`
		}
		if json.Unmarshal(l.Payload, &e) == nil && e.Type == "thread_settings_applied" {
			return e.Settings.Cwd
		}
	}
	return ""
}

// IDFromPath is the session id a file's name ends with:
// rollout-2026-12-23T16-00-00-<id>.jsonl, or .jsonl.gz once compressed
// (Lesson 43). "" if the name is not one New makes.
func IDFromPath(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), CompressedExt)
	const stamp = len("2006-01-02T15-04-05-")
	rest, ok := strings.CutPrefix(name, "rollout-")
	if !ok {
		return ""
	}
	rest, ok = strings.CutSuffix(rest, ".jsonl")
	if !ok || len(rest) <= stamp {
		return ""
	}
	return rest[stamp:]
}

// Find is the file of session id under dir, the sessions folder: ""
// if there is none. Codex finds it from its state database, or by
// looking through the files when that misses (a later lesson).
func Find(dir, id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\*?[`) {
		return "", fmt.Errorf("rollout: %q is no session id", id)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*", "*", "*", "rollout-*-"+id+".jsonl"))
	if err != nil {
		return "", err
	}
	// Compressed, the file has its .jsonl name and .gz (Lesson 43): the
	// .jsonl is the session's name, which Load and Open read either way.
	gz, err := filepath.Glob(filepath.Join(dir, "*", "*", "*", "rollout-*-"+id+".jsonl"+CompressedExt))
	if err != nil {
		return "", err
	}
	for _, m := range append(matches, gz...) {
		if IDFromPath(m) == id {
			return PlainPath(m), nil
		}
	}
	return "", nil
}

// Latest is the file under dir, the sessions folder, written to last,
// of a session that last ran in cwd (Saved.Cwd), if cwd is not "", and
// asked provider (SessionMeta.ModelProvider), if provider is not "". ""
// if there is none. The files are tried newest first, by when they were
// last written to, and the first that fits wins; one that cannot be read
// back (Load) fits none. Codex's exec resume --last picks the same way:
// the thread updated last, of the provider exec runs with, whose last
// turn_context has the cwd exec runs in, unless --all.
func Latest(dir, cwd, provider string) (string, error) {
	type file struct {
		path string
		mod  int64
	}
	var files []file
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir && errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll // no sessions yet
			}
			return err
		}
		if d.IsDir() || IDFromPath(path) == "" {
			return nil
		}
		if strings.HasSuffix(path, CompressedExt) {
			if _, err := os.Stat(PlainPath(path)); err == nil {
				return nil // the .jsonl is there too: read that one (Lesson 43)
			}
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone since
		}
		files = append(files, file{PlainPath(path), info.ModTime().UnixNano()})
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.SortStableFunc(files, func(a, b file) int {
		return cmp.Compare(b.mod, a.mod) // newest first
	})
	for _, f := range files {
		s, err := Load(f.path)
		if err != nil {
			continue // not a session to go on with
		}
		if (cwd == "" || s.Cwd() == cwd) && (provider == "" || s.Meta.ModelProvider == provider) {
			return f.path, nil
		}
	}
	return "", nil
}
