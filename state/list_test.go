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
