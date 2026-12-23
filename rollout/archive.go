package rollout

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Lesson 44: a session archived is out of the way, not gone: its file is
// moved out of the sessions folder into a folder of its own, beside it,
// and back when it is unarchived. Where the file is says whether the
// session is archived: nothing else needs to remember it. Codex's
// archived_sessions, the same.

// ArchivedSubDir is the folder of the archived sessions in the kcodex
// home, next to SubDir: Codex's archived_sessions. One folder, with no
// folders of the day: the files keep their names, which say the day.
const ArchivedSubDir = "archived_sessions"

// ArchivedDir is where ArchivedSubDir is for the sessions folder
// sessionsDir: beside it.
func ArchivedDir(sessionsDir string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(sessionsDir)), ArchivedSubDir)
}

// IsArchived: path is a file in an archived folder.
func IsArchived(path string) bool {
	return filepath.Base(filepath.Dir(path)) == ArchivedSubDir
}

// DayDir is the folder of the day below sessionsDir a session's file goes
// in, by the time its name starts with: rollout-2026-12-23T16-…-<id>.jsonl
// goes in sessionsDir/2026/12/23, as New put it there. Codex's
// rollout_date_parts, as it unarchives.
func DayDir(sessionsDir, name string) (string, error) {
	rest, ok := strings.CutPrefix(filepath.Base(name), "rollout-")
	if !ok || IDFromPath(name) == "" {
		return "", fmt.Errorf("rollout: %s: not the name of a session's file", name)
	}
	t, err := time.Parse("2006-01-02", rest[:len("2006-01-02")])
	if err != nil {
		return "", fmt.Errorf("rollout: %s: no day in its name: %w", name, err)
	}
	return filepath.Join(sessionsDir, t.Format("2006"), t.Format("01"), t.Format("02")), nil
}

// FindArchived is the file of archived session id, below sessionsDir's
// archived folder: its .jsonl name, compressed or not. "" if there is
// none.
func FindArchived(sessionsDir, id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\*?[`) {
		return "", fmt.Errorf("rollout: %q is no session id", id)
	}
	for _, ext := range []string{"", CompressedExt} {
		m, err := filepath.Glob(filepath.Join(ArchivedDir(sessionsDir), "rollout-*-"+id+".jsonl"+ext))
		if err != nil {
			return "", err
		}
		if len(m) > 0 {
			return PlainPath(m[0]), nil
		}
	}
	return "", nil
}

// Move moves the file of a session, path its .jsonl name, into dir: the
// .jsonl, the .gz, whichever is there, both if both are (Lesson 43). A
// file of the same name already in dir is not replaced: that is an error,
// and nothing is moved. A move that fails puts back those made before it.
// It returns the .jsonl name in dir, and undo, which moves them back.
// Codex moves each file of a thread the same way, and back if what comes
// after fails (restore_rollout_moves).
//
// The caller holds the session's writer lock: no one writes the file, or
// compresses it, meanwhile.
func Move(path, dir string) (moved string, undo func() error, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	type move struct{ from, to string }
	var moves []move
	for _, from := range []string{path, path + CompressedExt} {
		if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		to := filepath.Join(dir, filepath.Base(from))
		if _, err := os.Lstat(to); err == nil {
			return "", nil, fmt.Errorf("rollout: %s is there already", to)
		}
		moves = append(moves, move{from, to})
	}
	if len(moves) == 0 {
		return "", nil, fmt.Errorf("rollout: %s: %w", path, fs.ErrNotExist)
	}
	undo = func() error {
		var errs []error
		for i := len(moves) - 1; i >= 0; i-- {
			if _, err := os.Lstat(moves[i].to); err == nil {
				errs = append(errs, os.Rename(moves[i].to, moves[i].from))
			}
		}
		return errors.Join(errs...)
	}
	for _, m := range moves {
		if err := os.Rename(m.from, m.to); err != nil {
			if uerr := undo(); uerr != nil {
				return "", nil, fmt.Errorf("rollout: move %s: %w; moving back: %w", m.from, err, uerr)
			}
			return "", nil, err
		}
	}
	return filepath.Join(dir, filepath.Base(path)), undo, nil
}
