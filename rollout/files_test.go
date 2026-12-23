package rollout

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Lesson 46: the ids of later files of a session, newer than meta().ID.
const (
	laterFile  = "019b4a2f-0000-7000-8000-000000000001"
	latestFile = "019b4a30-0000-7000-8000-000000000001"
)

// later writes a later file of session meta().ID, with id file, whose
// first line points at base, made at the time at: its own lines after.
func later(t *testing.T, dir, file string, base HistoryPosition, at time.Time, items ...Item) string {
	t.Helper()
	m := meta()
	m.HistoryBase = &base
	r, err := New(dir, m, Options{Now: func() time.Time { return at }, FileID: file})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	if err := r.Append(items...); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return r.Path()
}

// TestFileNames: a later file of a session is named for the session, then
// for itself; each id reads back from the name. A name with two ids that
// is not one New makes has none.
func TestFileNames(t *testing.T) {
	dir := t.TempDir()
	first := written(t, dir, meta(), message("one"))
	at := time.Date(2026, 12, 24, 9, 30, 0, 0, time.Local)
	f := later(t, dir, laterFile, HistoryPosition{ThreadID: meta().ID, EndOrdinalExclusive: 2, EndByteOffset: uint64(len(readAll(t, first)))}, at)
	if want := "rollout-2026-12-24T09-30-00-" + meta().ID + "_" + laterFile + ".jsonl"; filepath.Base(f) != want {
		t.Errorf("name = %s, want %s", filepath.Base(f), want)
	}
	for _, c := range []struct{ path, id, file string }{
		{first, meta().ID, meta().ID},
		{f, meta().ID, laterFile},
		{f + CompressedExt, meta().ID, laterFile},
		{"rollout-2026-12-24T09-30-00-a__b.jsonl", "", ""},
		{"rollout-2026-12-24T09-30-00-_b.jsonl", "", ""},
		{"rollout-2026-12-24T09-30-00-a_.jsonl", "", ""},
	} {
		if id, file := IDFromPath(c.path), FileIDFromPath(c.path); id != c.id || file != c.file {
			t.Errorf("%s: ids %q, %q; want %q, %q", filepath.Base(c.path), id, file, c.id, c.file)
		}
	}
	// Read back, a line says which file it is in: the later one's own id.
	s, err := LoadHistory(f, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Lines[len(s.Lines)-1].File; got != laterFile {
		t.Errorf("the later file's line is in %q", got)
	}
	if s.Meta.ID != meta().ID || history(s.Lines) != "meta 1, msg one, meta 1" {
		t.Errorf("read back: %s, %s", s.Meta.ID, history(s.Lines))
	}
}

// readAll is the file at path, as it is.
func readAll(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestNewestFile: of a session's files, Find is its newest, by its file
// id, whatever its day or its time: an older file written to since, a
// newer one compressed. SessionFiles has them all, oldest first; FindFile
// finds each by its own id, archived too.
func TestNewestFile(t *testing.T) {
	dir := t.TempDir()
	first := written(t, dir, meta(), message("one"))
	base := HistoryPosition{ThreadID: meta().ID, EndOrdinalExclusive: 2, EndByteOffset: uint64(len(readAll(t, first)))}
	// Made on an earlier day than the first file: the name's time does
	// not say which is newer.
	mid := later(t, dir, laterFile, base, time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local))
	last := later(t, dir, latestFile, base, time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local))
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(first, future, future); err != nil { // the first written to last
		t.Fatal(err)
	}
	if got, err := Find(dir, meta().ID); err != nil || got != last {
		t.Fatalf("Find = %s, %v; want the newest, %s", got, err, last)
	}
	compress(t, last)
	if got, _ := Find(dir, meta().ID); got != last {
		t.Errorf("Find of the newest compressed = %s", got)
	}
	all, err := SessionFiles(dir, meta().ID)
	if err != nil || !slices.Equal(all, []string{first, mid, last}) {
		t.Errorf("SessionFiles = %v, %v", all, err)
	}
	if got := Current([]string{last, first, mid}); !slices.Equal(got, []string{last}) {
		t.Errorf("Current = %v", got)
	}
	for file, want := range map[string]string{meta().ID: first, laterFile: mid, latestFile: last, "019b4a31-0000-7000-8000-000000000001": ""} {
		if got, err := FindFile(dir, file); err != nil || got != want {
			t.Errorf("FindFile(%s) = %s, %v; want %s", file, got, err, want)
		}
	}
	// Archived, all of them: found there the same way.
	for _, f := range all {
		if _, _, err := Move(f, ArchivedDir(dir)); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := Find(dir, meta().ID); got != "" {
		t.Errorf("Find of an archived session = %s", got)
	}
	got, err := FindArchived(dir, meta().ID)
	if err != nil || FileIDFromPath(got) != latestFile {
		t.Errorf("FindArchived = %s, %v", got, err)
	}
	if got, _ := FindFile(dir, laterFile); filepath.Dir(got) != ArchivedDir(dir) {
		t.Errorf("FindFile of an archived file = %s", got)
	}
}

// compress compresses the file at path, as Lesson 43's Compress does.
func compress(t *testing.T, path string) {
	t.Helper()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gz-")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCompressed(tmp, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp.Name(), path+CompressedExt); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// TestLatestNewestFile: Latest goes by a session's newest file only: an
// older one written to last, in another directory, is not it.
func TestLatestNewestFile(t *testing.T) {
	dir := t.TempDir()
	m := meta()
	m.Cwd = "/old"
	first := written(t, dir, m, message("one"))
	base := HistoryPosition{ThreadID: m.ID, EndOrdinalExclusive: 2, EndByteOffset: uint64(len(readAll(t, first)))}
	m.Cwd, m.HistoryBase = "/new", &base
	r, err := New(dir, m, Options{Now: clock(), FileID: laterFile})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(first, future, future); err != nil {
		t.Fatal(err)
	}
	for cwd, want := range map[string]string{"/old": "", "/new": r.Path(), "": r.Path()} {
		if got, err := Latest(dir, cwd, ""); err != nil || got != want {
			t.Errorf("Latest(%q) = %s, %v; want %q", cwd, got, err, want)
		}
	}
}

// TestReferencesOfFiles: a session's files point at its older ones; that
// is no reference to it. Another session's file pointing at any of them
// is one, at an older one too.
func TestReferencesOfFiles(t *testing.T) {
	dir := t.TempDir()
	first := written(t, dir, meta(), message("one"), message("two"))
	p, err := Load(first)
	if err != nil {
		t.Fatal(err)
	}
	later(t, dir, laterFile, After(p.Lines[1]), time.Now())
	if refs, err := References(dir, meta().ID); err != nil || len(refs) != 0 {
		t.Fatalf("References of its own files = %v, %v", refs, err)
	}
	forked(t, dir, forkID, After(p.Lines[2])) // points at the first file
	refs, err := References(dir, meta().ID)
	if err != nil || !slices.Equal(refs, []string{forkID}) {
		t.Errorf("References = %v, %v", refs, err)
	}
	if !strings.HasSuffix(first, meta().ID+".jsonl") {
		t.Errorf("first file %s", first)
	}
}
