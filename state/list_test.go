package state

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestRefresh: a file the index does not know is read; one written to
// since its row was read is read again; a row whose file is gone is
// dropped; a file as its row says is not read.
func TestRefresh(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	pa, a := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "first", 10)...)
	pc, c := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "gone soon", 1)...)
	x, _ := open(t, dir)

	_, b := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "unknown", 2)...) // no Sync: an older kcodex wrote it
	appendText(t, pa, cwdLine("/v"))                                              // written to again, no Sync
	if err := os.Remove(pc); err != nil {
		t.Fatal(err)
	}

	re, err := x.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	if re != (Refreshed{Read: 2, Dropped: 1}) {
		t.Errorf("Refresh = %+v, want 2 read (the new, the grown), 1 dropped", re)
	}
	if r := row(t, x, b); r.Title != "unknown" {
		t.Errorf("row of the file it did not know = %+v", r)
	}
	if r := row(t, x, a); r.Cwd != "/v" || r.Offset != size(t, pa) {
		t.Errorf("row of the grown file = %+v, want it read to the end", r)
	}
	if hasRow(t, x, c) {
		t.Errorf("row of %s kept, its file gone", c)
	}

	if re, err := x.Refresh(); err != nil || re != (Refreshed{}) {
		t.Errorf("Refresh again = %+v, %v; want nothing read: nothing changed", re, err)
	}
}

// TestRefreshCompressed: a compressed file is the row's file, by the path
// of its .jsonl, as Sync names it (Lesson 43): the row kept, not read
// again, the .gz having the time of the file it replaced.
func TestRefreshCompressed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	pa, a := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "cold", 3)...)
	x, _ := open(t, dir)
	later := func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }
	if rep, err := rollout.Compress(context.Background(), dir, rollout.CompressOptions{Now: later}); err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	re, err := x.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	r := row(t, x, a)
	if r.RolloutPath != pa || r.Title != "cold" || re != (Refreshed{}) {
		t.Errorf("Refresh = %+v, row = %+v; want the row kept, by its .jsonl", re, r)
	}
}

// TestScan: with no index, the rows are read from the files, each time.
func TestScan(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	_, a := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "one", 1)...)
	_, b := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "two", 1)...)
	rows, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.ID)
	}
	want := []string{a, b}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("Scan = %v, want %v", got, want)
	}
	if rows, err := Scan(filepath.Join(t.TempDir(), "none")); err != nil || len(rows) != 0 {
		t.Errorf("Scan of no folder = %v, %v", rows, err)
	}
}

// TestArchivedRow: a file in the archived folder (Lesson 44) is an
// archived row: Find and Latest pass it by, FindArchived finds it; moved
// back, it is as before.
func TestArchivedRow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	pa, a := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "old", 1)...)
	pb, _ := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "new", 1)...)
	touch(t, pa, 2) // a was written to last
	touch(t, pb, 1)
	x, _ := open(t, dir)
	moved, _, err := rollout.Move(pa, rollout.ArchivedDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Sync(moved); err != nil {
		t.Fatal(err)
	}
	if r := row(t, x, a); !r.Archived || r.RolloutPath != moved || r.Title != "old" {
		t.Errorf("row = %+v, want it archived, at %s", r, moved)
	}
	if got, err := x.Find(a); got != "" || err != nil {
		t.Errorf("Find = %q, %v; want none: archived", got, err)
	}
	if got, err := x.FindArchived(a); got != moved || err != nil {
		t.Errorf("FindArchived = %q, %v; want %s", got, err, moved)
	}
	if got, err := x.Latest("", ""); got != pb || err != nil {
		t.Errorf("Latest = %q, %v; want %s, the archived passed by", got, err, pb)
	}

	if _, _, err := rollout.Move(moved, filepath.Dir(pa)); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Find(a); got != pa || err != nil {
		t.Errorf("Find, moved back with no Sync = %q, %v; want %s, found and put right", got, err, pa)
	}
	if r := row(t, x, a); r.Archived {
		t.Errorf("row = %+v, want it not archived", r)
	}
}

// TestForget: the row goes; there was one, or not.
func TestForget(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	_, a := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "x", 1)...)
	x, _ := open(t, dir)
	if had, err := x.Forget(a); !had || err != nil {
		t.Errorf("Forget = %v, %v; want there was a row", had, err)
	}
	if hasRow(t, x, a) {
		t.Error("the row is still there")
	}
	if had, err := x.Forget(a); had || err != nil {
		t.Errorf("Forget again = %v, %v; want none", had, err)
	}
}
