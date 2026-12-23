package rollout

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Lesson 44: a session can be given a name, to be found by it, and
// listed with it in place of its first message. The names are not in the
// sessions' files, but in a file of their own beside the sessions folder,
// as Codex keeps them (rollout's session_index.rs): one line per name
// given, appended, never changed; a session's name is its last line. The
// same file, line for line, as Codex's, so that what one writes the
// other reads.

const (
	// NamesFile is the file of the names, in the kcodex home, next to
	// SubDir: Codex's session_index.jsonl.
	NamesFile = "session_index.jsonl"
	// namesLockFile is the lock each change of NamesFile takes:
	// Codex's session_index.jsonl.lock. A file of its own, never
	// replaced: the names file is, by RemoveNames.
	namesLockFile = "session_index.jsonl.lock"
)

// NameEntry is a line of NamesFile: session ID was named ThreadName at
// UpdatedAt. Codex's SessionIndexEntry.
type NameEntry struct {
	ID         string `json:"id"`
	ThreadName string `json:"thread_name"`
	UpdatedAt  string `json:"updated_at"`
}

// NamesPath is where NamesFile is for the sessions folder sessionsDir:
// beside it.
func NamesPath(sessionsDir string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsDir)), NamesFile)
}

// NormalizeName is name as a session is named it: without the spaces
// around it. "" if nothing else is left: no name. Codex's
// normalize_thread_name.
func NormalizeName(name string) string { return strings.TrimSpace(name) }

// AppendName names session id name, at now: a line at the end of the
// names file, under its lock. The lines before stay: the last one of an
// id is its name.
func AppendName(sessionsDir, id, name string, now time.Time) error {
	b, err := json.Marshal(NameEntry{ID: id, ThreadName: name, UpdatedAt: now.UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return err
	}
	return withNamesLock(sessionsDir, func() error {
		f, err := os.OpenFile(NamesPath(sessionsDir), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		if _, err := f.Write(append(b, '\n')); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	})
}

// latestNames reads the names file: the last line of each id, and where
// it is (its number). A line that cannot be read is passed by, as Codex
// passes it by. No file: no name.
func latestNames(sessionsDir string) (map[string]NameEntry, map[string]int, error) {
	f, err := os.Open(NamesPath(sessionsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	latest, at := map[string]NameEntry{}, map[string]int{}
	r := bufio.NewReader(f)
	for n := 0; ; n++ {
		b, err := r.ReadBytes('\n')
		var e NameEntry
		if json.Unmarshal(bytes.TrimSpace(b), &e) == nil && e.ID != "" {
			latest[e.ID], at[e.ID] = e, n
		}
		if err != nil {
			break // the end; a line half written is passed by
		}
	}
	return latest, at, nil
}

// Names are the names of the sessions, by id: each one's last, if it is
// not "". Codex reads the file from its end, and takes the first name it
// meets of each id (find_thread_names_by_ids); from the start, the last
// one met is the same line.
func Names(sessionsDir string) (map[string]string, error) {
	latest, _, err := latestNames(sessionsDir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(latest))
	for id, e := range latest {
		if n := NormalizeName(e.ThreadName); n != "" {
			names[id] = n
		}
	}
	return names, nil
}

// ByName are the sessions named name now, the last named first: a name a
// session had before it was named again is not its name.
func ByName(sessionsDir, name string) ([]string, error) {
	latest, at, err := latestNames(sessionsDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for id, e := range latest {
		if e.ThreadName == name {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return at[b] - at[a] })
	return out, nil
}

// RemoveNames takes every name of session id out of the names file: the
// file written again without its lines, to a file beside it, put in its
// place. Under the lock, as AppendName: a name given meanwhile is not
// lost. Codex's remove_thread_name_entries.
func RemoveNames(sessionsDir, id string) error {
	path := NamesPath(sessionsDir)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return withNamesLock(sessionsDir, func() error {
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var keep bytes.Buffer
		removed := false
		for line := range bytes.Lines(b) {
			var e NameEntry
			if json.Unmarshal(bytes.TrimSpace(line), &e) == nil && e.ID == id {
				removed = true
				continue
			}
			keep.Write(bytes.TrimRight(line, "\n"))
			keep.WriteByte('\n')
		}
		if !removed {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(path), "session-index-")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name()) // if it is not renamed
		if err := tmp.Chmod(info.Mode().Perm()); err != nil {
			_ = tmp.Close()
			return err
		}
		if _, err := tmp.Write(keep.Bytes()); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		return os.Rename(tmp.Name(), path)
	})
}

// namesWait is how long a change of the names file waits for its lock:
// Codex's 30 seconds. A var: a test makes it short.
var namesWait = 30 * time.Second

// withNamesLock runs change holding the names file's lock: flock on a
// file of its own, taken every 50ms, for namesWait at most, as Codex's
// with_session_index_lock.
func withNamesLock(sessionsDir string, change func() error) error {
	home := filepath.Dir(filepath.Clean(sessionsDir))
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(home, namesLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() // lets go of the lock
	deadline := time.Now().Add(namesWait)
	for {
		ok, err := tryLock(f, true)
		if err != nil {
			return err
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("rollout: timed out waiting for the session index lock; " +
				"another kcodex process may be stopped while it holds it")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return change()
}
