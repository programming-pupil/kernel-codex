package rollout

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
)

// Lesson 40: a process that is asked to quit in the middle of a turn
// (kcodex exec on SIGTERM) suspends it: the turn stops, its file closed,
// with no turn_aborted (session.Suspend). The file alone cannot tell such
// a turn from one the process died in: both are the last turn started,
// and never ended. So the process that suspends it leaves a note too,
// Suspended, for the next one to go on with that turn, and with no other.
//
// The note is written whole, or not at all: to a file of its own in the
// same folder first, renamed into place then, as Codex writes its daemon's
// note of the turns it stopped (app-server-transport's daemon_recovery.rs,
// write_atomically). It is written once the session's file is closed, and
// its writer lock let go of: whoever sees the note can take the lock.
//
// It is taken once: whoever goes on with the session reads it, and
// removes it, a note that cannot be read too. Codex's daemon does the
// same as it starts: "Even malformed or temporarily unreadable snapshots
// belong to this generation only" (app-server's daemon_thread_recovery.rs).

// SuspendedSubDir is the folder of the notes in the kcodex home, next to
// SubDir.
const SuspendedSubDir = "suspended-turns"

// SuspendedDir is where the notes of the sessions in dir, the sessions
// folder of a kcodex home, go: beside it, in the home.
func SuspendedDir(sessionsDir string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsDir)), SuspendedSubDir)
}

// Suspended is the note of a turn suspended: the session's id, and the
// turn's. What the turn asked for by itself is in the session's file, on
// its turn_context line: the access program (session.Restored.Open).
type Suspended struct {
	ThreadID    string    `json:"thread_id"`
	TurnID      string    `json:"turn_id"`
	SuspendedAt time.Time `json:"suspended_at"`
}

// SaveSuspended writes note n in dir, as <thread id>.json, in place of
// any note of that session there was.
func SaveSuspended(dir string, n Suspended) error {
	if !ids.Valid(n.ThreadID) || n.TurnID == "" {
		return fmt.Errorf("rollout: suspended turn: no session id or no turn id: %+v", n)
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".suspended-*")
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), suspendedPath(dir, n.ThreadID))
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("rollout: suspended turn: %w", err)
	}
	return nil
}

// TakeSuspended reads the note session id has in dir, and removes it:
// ok is false if it has none. A note that cannot be read is removed all
// the same, and the error says so. Take it holding the session's writer
// lock (Open): no one else can go on with the session then.
func TakeSuspended(dir, id string) (n Suspended, ok bool, err error) {
	if !ids.Valid(id) {
		return Suspended{}, false, fmt.Errorf("rollout: %q is no session id", id)
	}
	path := suspendedPath(dir, id)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Suspended{}, false, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &n)
		if err == nil && (n.ThreadID != id || n.TurnID == "") {
			err = errors.New("not a note of this session")
		}
	}
	if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && err == nil {
		err = rerr
	}
	if err != nil {
		return Suspended{}, false, fmt.Errorf("rollout: suspended turn of %s: %w", id, err)
	}
	return n, true, nil
}

func suspendedPath(dir, id string) string {
	return filepath.Join(dir, id+".json")
}
