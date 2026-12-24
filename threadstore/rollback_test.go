package threadstore_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// threeTurns makes a session in l with three turns ended: its id and file.
func threeTurns(t *testing.T, l *threadstore.Local) (string, string) {
	t.Helper()
	id := ids.NewV7()
	th, err := l.Create(storetest.Meta(id))
	if err == nil {
		err = th.Persist()
	}
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 3; n++ {
		storetest.Turn(t, th, n, "task_complete")
	}
	if err := th.Close(); err != nil {
		t.Fatal(err)
	}
	return id, th.Path()
}

// history is what session id's history says, as storetest.History has it.
func history(t *testing.T, l *threadstore.Local, id string) []string {
	t.Helper()
	saved, err := l.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return storetest.History(t, saved)
}

// files are the names of the files below dir whose names start with
// prefix, in the order of their paths.
func files(t *testing.T, dir, prefix string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), prefix) {
			out = append(out, filepath.Base(path))
		}
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

// TestRollbackFiles: Local leaves the file as it was, byte for byte, and
// writes a new one, named with its own id after the session's, of one
// line that points at what it keeps. Rolled back again to before a turn
// of the first file, the newest points into it, past the second one's
// first line.
func TestRollbackFiles(t *testing.T) {
	l, dir := local(t, false)
	id, first := threeTurns(t, l)
	before, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond) // UUIDv7 ids of another millisecond: in order
	if _, err := l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(first)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the first file changed: %v", err)
	}
	second, err := rollout.Find(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if rollout.IDFromPath(second) != id || rollout.FileIDFromPath(second) == id || !strings.Contains(filepath.Base(second), id+"_") || lines(t, second) != 1 {
		t.Fatalf("the new file: %s, %d lines; want one line, named for the session and a file id of its own", filepath.Base(second), lines(t, second))
	}
	meta, err := rollout.ReadMeta(second)
	if err != nil {
		t.Fatal(err)
	}
	if b := meta.HistoryBase; b == nil || b.ThreadID != id || b.EndOrdinalExclusive != 1+2*3 || b.EndByteOffset == 0 {
		t.Fatalf("history_base %+v, want just past turn 2 of the first file", meta.HistoryBase)
	}
	// Go on with it, then roll back to before turn 3, its own.
	saved, th, err := l.Resume(id)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Inherited != 1+2*3 {
		t.Errorf("Inherited %d, want the 7 lines of the first file", saved.Inherited)
	}
	storetest.Turn(t, th, 3, "task_complete")
	if err := th.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	if _, err := l.Rollback(threadstore.RollbackParams{ID: id, Before: "3"}); err != nil {
		t.Fatal(err)
	}
	third, _ := rollout.Find(dir, id)
	meta, _ = rollout.ReadMeta(third)
	if b := meta.HistoryBase; third == second || b == nil || b.ThreadID != id || b.EndOrdinalExclusive != 1+2*3 {
		t.Errorf("rolled back to the end of the first file: history_base %+v, want it pointing into the first file, past the second's first line", b)
	}
	if got := files(t, dir, "rollout-"); len(got) != 3 {
		t.Errorf("files %q, want all three", got)
	}
	if h := history(t, l, id); !slices.Equal(h, []string{"task_started 1", "1", "task_complete 1", "task_started 2", "2", "task_complete 2"}) {
		t.Errorf("history %q", h)
	}
}

// TestRollbackStopped: Rollback stopped after any of its steps, as by a
// crash, leaves the session as it was: all its turns, listed once, the
// index of its file; the file it was writing, if any, under a name no one
// reads. Rollback again does it. But with an index, once the index names
// the new file, the session is rolled back: the next to read it does the
// rename.
func TestRollbackStopped(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		for _, step := range []string{"read", "staged", "repointed"} {
			if indexed && step == "repointed" {
				continue // TestRollbackDoneByReader
			}
			t.Run(step, func(t *testing.T) {
				l, dir := local(t, indexed)
				id, first := threeTurns(t, l)
				crash := errors.New("crash")
				restore := threadstore.SetRollbackStep(func(s string) error {
					if s == step {
						return crash
					}
					return nil
				})
				_, err := l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
				restore()
				if !errors.Is(err, crash) {
					t.Fatalf("Rollback = %v, want it stopped after %s", err, step)
				}
				if h := history(t, l, id); len(h) != 9 {
					t.Errorf("stopped after %s: %q, want all three turns", step, h)
				}
				page, err := l.List(threadstore.ListParams{})
				if err != nil || len(page.Items) != 1 || page.Items[0].Path != first {
					t.Errorf("stopped after %s: listed %+v, %v; want the session once, its first file", step, page.Items, err)
				}
				if got := files(t, dir, "rollout-"); len(got) != 1 {
					t.Errorf("stopped after %s: files %q, want the first only", step, got)
				}
				if _, err := l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); err != nil {
					t.Fatalf("Rollback again: %v", err)
				}
				if h := history(t, l, id); len(h) != 6 {
					t.Errorf("rolled back again: %q, want turns 1 and 2", h)
				}
				page, _ = l.List(threadstore.ListParams{})
				if len(page.Items) != 1 || page.Items[0].Path == first {
					t.Errorf("rolled back again: listed %+v, want the session once, its new file", page.Items)
				}
			})
		}
	}
}

// TestRollbackChanged: if the index is moved on to another file of the
// session while the new file is being written, as another process
// rolling it back would, Rollback is refused, ErrChanged, and its file
// removed: the other process's stays the session's.
func TestRollbackChanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	x, _, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	l, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: x})
	if err != nil {
		t.Fatal(err)
	}
	id, first := threeTurns(t, l)
	var other string
	restore := threadstore.SetRollbackStep(func(step string) error {
		if step != "staged" {
			return nil
		}
		// Another process: a file of its own, newer, the index moved on.
		meta, err := rollout.ReadMeta(first)
		if err != nil {
			return err
		}
		s, err := rollout.Stage(dir, meta, rollout.Options{FileID: ids.NewV7()})
		if err != nil {
			return err
		}
		if err := s.Commit(); err != nil {
			return err
		}
		other = s.Path
		_, err = x.Repoint(id, first, other, other)
		return err
	})
	defer restore()
	if _, err := l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); !errors.Is(err, threadstore.ErrChanged) {
		t.Fatalf("Rollback = %v, want ErrChanged", err)
	}
	if got := files(t, dir, ".rollout-"); len(got) != 0 {
		t.Errorf("left %q: its file is removed", got)
	}
	if got, err := x.Find(id); err != nil || got != other {
		t.Errorf("Find = %s, %v; want the other process's file", got, err)
	}
}

// TestRollbackSuspendedNote: the note of a turn suspended is taken: that
// turn is dropped, and its number is the next turn's.
func TestRollbackSuspendedNote(t *testing.T) {
	l, dir := local(t, false)
	id, _ := threeTurns(t, l)
	notes := rollout.SuspendedDir(dir)
	if err := rollout.SaveSuspended(notes, rollout.Suspended{ThreadID: id, TurnID: "3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); err != nil {
		t.Fatal(err)
	}
	if n, ok, err := rollout.TakeSuspended(notes, id); ok || err != nil {
		t.Errorf("the note is still there: %+v, %v", n, err)
	}
}

// TestRollbackArchiveFiles: a session rolled back is archived with all its
// files, brought back with all of them, each into the folder of its day,
// and deleted with all of them.
func TestRollbackArchiveFiles(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		l, dir := local(t, indexed)
		id, _ := threeTurns(t, l)
		time.Sleep(time.Millisecond)
		if _, err := l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); err != nil {
			t.Fatal(err)
		}
		if err := l.Archive(id); err != nil {
			t.Fatal(err)
		}
		archived := rollout.ArchivedDir(dir)
		if got, in := files(t, dir, "rollout-"), files(t, archived, "rollout-"); len(got) != 0 || len(in) != 2 {
			t.Errorf("archived: %q left, %q archived; want both archived", got, in)
		}
		if err := l.Unarchive(id); err != nil {
			t.Fatal(err)
		}
		if got, in := files(t, dir, "rollout-"), files(t, archived, "rollout-"); len(got) != 2 || len(in) != 0 {
			t.Errorf("unarchived: %q back, %q left; want both back", got, in)
		}
		if h := history(t, l, id); len(h) != 6 {
			t.Errorf("unarchived: %q, want turns 1 and 2", h)
		}
		if err := l.Delete(id); err != nil {
			t.Fatal(err)
		}
		if got, in := files(t, dir, "rollout-"), files(t, archived, "rollout-"); len(got)+len(in) != 0 {
			t.Errorf("deleted: %q, %q left", got, in)
		}
	}
}

// TestRollbackDoneByReader: with an index, a rollback stopped after the
// index names its new file, before the rename, is done: whoever reads the
// session next renames the file (Find, a list, Latest), and the session
// is rolled back. A reader that comes in while Rollback runs does the
// same, and Rollback finds the rename done.
func TestRollbackDoneByReader(t *testing.T) {
	// A reader: the file it says is the session's.
	type reader struct {
		name string
		read func(x *state.Index, l *threadstore.Local, id string) (string, error)
	}
	readers := []reader{
		{"Find", func(x *state.Index, _ *threadstore.Local, id string) (string, error) { return x.Find(id) }},
		{"List", func(_ *state.Index, l *threadstore.Local, _ string) (string, error) {
			page, err := l.List(threadstore.ListParams{})
			if err != nil {
				return "", err
			}
			if len(page.Items) != 1 {
				return "", fmt.Errorf("listed %d sessions, want 1", len(page.Items))
			}
			return page.Items[0].Path, nil
		}},
		{"Latest", func(x *state.Index, _ *threadstore.Local, _ string) (string, error) { return x.Latest("", "") }},
	}
	for _, crash := range []bool{true, false} {
		for _, rd := range readers {
			t.Run(fmt.Sprintf("%s/crash=%v", rd.name, crash), func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "sessions")
				x, _, err := state.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				l, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: x})
				if err != nil {
					t.Fatal(err)
				}
				id, first := threeTurns(t, l)
				stop := errors.New("crash")
				var said string
				restore := threadstore.SetRollbackStep(func(step string) error {
					if step != "repointed" {
						return nil
					}
					if crash {
						return stop
					}
					said, err = rd.read(x, l, id) // in between: the rename not done yet
					return err
				})
				_, err = l.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
				restore()
				if crash && !errors.Is(err, stop) || !crash && err != nil {
					t.Fatalf("Rollback = %v", err)
				}
				if crash {
					if said, err = rd.read(x, l, id); err != nil {
						t.Fatal(err)
					}
				}
				if said == first || rollout.IDFromPath(said) != id {
					t.Errorf("%s said %s; want the new file", rd.name, said)
				}
				path, err := x.Find(id)
				if err != nil || path == first || rollout.IDFromPath(path) != id {
					t.Fatalf("Find = %s, %v; want the new file", path, err)
				}
				if got := files(t, dir, "rollout-"); len(got) != 2 {
					t.Errorf("files %q, want both", got)
				}
				if got := files(t, dir, ".rollout-"); len(got) != 0 {
					t.Errorf("left %q: the rename not done", got)
				}
				if h := history(t, l, id); len(h) != 6 {
					t.Errorf("history %q, want turns 1 and 2", h)
				}
				if _, err := x.Refresh(); err != nil {
					t.Fatal(err)
				}
				if again, _ := x.Find(id); again != path {
					t.Errorf("after a Refresh, Find = %s, want %s still", again, path)
				}
			})
		}
	}
}

// TestNewerFileID: an id made in the same millisecond as the file's sorts
// before it half the time; NewerFileID's never does, 200 times over. Only
// a clock that went back is given up on, and Rollback says so.
func TestNewerFileID(t *testing.T) {
	session := ids.NewV7()
	named := func(file string) string {
		return "rollout-2026-01-02T03-04-05-" + session + "_" + file + ".jsonl"
	}
	for range 200 {
		old := ids.NewV7()
		if id := threadstore.NewerFileID(named(old)); id <= old {
			t.Fatalf("NewerFileID after %s = %s, want one that sorts after it", old, id)
		}
	}
	ahead := "ffffffff-ffff-7fff-bfff-ffffffffffff"
	if id := threadstore.NewerFileID(named(ahead)); id >= ahead {
		t.Errorf("NewerFileID after %s = %s, want a UUID of now", ahead, id)
	}
}
