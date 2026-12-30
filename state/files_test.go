package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// laterFile writes a later file of session id, whose first file is at
// first: it points at all of the first (Lesson 46), with lines of its own
// after. It returns its path.
func laterFile(t *testing.T, dir, id, first string, lines ...rollout.Item) string {
	t.Helper()
	return keeping(t, dir, first, 0, lines...)
}

// keeping writes a later file of the session whose first file is at
// first, as a rollback does: it points at the first keep lines of it, all
// if keep is 0, with lines of its own after. It returns its path.
func keeping(t *testing.T, dir, first string, keep int, lines ...rollout.Item) string {
	t.Helper()
	s, err := rollout.Load(first)
	if err != nil {
		t.Fatal(err)
	}
	if keep == 0 {
		keep = len(s.Lines)
	}
	m := s.Meta
	base := rollout.After(s.Lines[keep-1])
	m.HistoryBase = &base
	time.Sleep(time.Millisecond) // a newer file id than the session's
	rec, err := rollout.New(dir, m, rollout.Options{FileID: ids.NewV7()})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Append(lines...); err != nil {
		t.Fatal(err)
	}
	if err := rec.Persist(); err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	return rec.Path()
}

// TestRowOfNewestFile: of a session with two files, the row is of its
// newest, built or refreshed: the older written to since too. A Sync of
// the older does not take the row back to it; only if the newer is gone.
func TestRowOfNewestFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	first, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hello", 5)...)
	newer := laterFile(t, dir, id, first, turn("2", "/v", "gpt-6-luna", "again", 7)...)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(first, future, future); err != nil {
		t.Fatal(err)
	}
	x, o := open(t, dir)
	if !o.Built || o.Files != 1 {
		t.Errorf("Open = %+v, want one file read", o)
	}
	if r := row(t, x, id); r.RolloutPath != newer || r.Cwd != "/v" || r.Title != "hello" || r.TokensUsed != 12 {
		t.Fatalf("row = %+v, want it of the newer file, titled from the history it points at", r)
	}
	if _, err := x.Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := x.Sync(first); err != nil {
		t.Fatal(err)
	}
	if r := row(t, x, id); r.RolloutPath != newer {
		t.Errorf("after Refresh and a Sync of the older file, row of %s", r.RolloutPath)
	}
	if got, err := x.Latest("/w", ""); err != nil || got != "" {
		t.Errorf("Latest(/w) = %q, %v: the older file is not one to go on with", got, err)
	}
	// The newer gone: the older is the session's again.
	if err := os.Remove(newer); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Find(id); err != nil || got != first {
		t.Errorf("Find with the newer gone = %q, %v; want %s", got, err, first)
	}
}

// TestRepoint: the row moves to the new file only if it is of the file
// the caller read; until the new file is renamed to where the row says,
// Find finds the old one, and puts the row back.
func TestRepoint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	first, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hello", 5)...)
	x, _ := open(t, dir)
	read := laterFile(t, dir, id, first)
	to := filepath.Join(filepath.Dir(read), "rollout-2026-12-24T10-00-00-"+id+"_"+rollout.FileIDFromPath(read)+".jsonl")
	if read == to {
		t.Fatal("the same name")
	}
	if moved, err := x.Repoint(id, "/elsewhere/"+filepath.Base(first), to, read); err != nil || moved {
		t.Fatalf("Repoint from a file the row is not of = %v, %v", moved, err)
	}
	if moved, err := x.Repoint(id, first, to, read); err != nil || !moved {
		t.Fatalf("Repoint = %v, %v", moved, err)
	}
	if r := row(t, x, id); r.RolloutPath != to {
		t.Fatalf("row of %s, want %s", r.RolloutPath, to)
	}
	// Never renamed: the row names a file that is not there.
	if err := os.Remove(read); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Find(id); err != nil || got != first {
		t.Errorf("Find = %q, %v; want the old file", got, err)
	}
	if r := row(t, x, id); r.RolloutPath != first {
		t.Errorf("row of %s, want it back on the old file", r.RolloutPath)
	}
}

// TestRowOfRolledBack: the row of a file a rollback left, with no turn of
// its own yet, has the folder, model and reasoning effort the history it
// points at last ran with, its title; and its tokens, for they were used
// (Lesson 89).
func TestRowOfRolledBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	items := append(turn("1", "/w", "gpt-6-luna", "hello", 5), turn("2", "/v", "gpt-6", "again", 7)...)
	first, id := session(t, dir, "/w", items...)
	newer := keeping(t, dir, first, 1+5) // the session_meta, turn 1
	x, _ := open(t, dir)
	if r := row(t, x, id); r.RolloutPath != newer || r.Cwd != "/w" || r.Model != "gpt-6-luna" || r.ReasoningEffort != "low" || r.Title != "hello" || r.TokensUsed != 5 {
		t.Errorf("row = %+v, want that of turn 1", r)
	}
}
