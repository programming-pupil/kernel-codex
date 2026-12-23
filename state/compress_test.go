package state

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestCompressed: sessions whose files were compressed (Lesson 43) are
// found as before, by their .jsonl name; an index built from the
// compressed files has the same rows; a session resumed, its file put
// back and written to, is found by where it ran last.
func TestCompressed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	pa, ida := session(t, dir, "/a", turn("1", "/a", "gpt-6-luna", "a", 1)...)
	pb, idb := session(t, dir, "/b", turn("1", "/b", "gpt-6-luna", "b", 1)...)
	touch(t, pa, 1)
	touch(t, pb, 2)
	x, _ := open(t, dir)
	before := []Row{row(t, x, ida), row(t, x, idb)}

	later := func() time.Time { return time.Date(2027, 1, 23, 0, 0, 0, 0, time.UTC) }
	rep, err := rollout.Compress(context.Background(), dir, rollout.CompressOptions{Now: later})
	if err != nil || rep.Compressed != 2 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	if got, err := x.Find(ida); got != pa || err != nil {
		t.Errorf("Find = %q, %v; want %s", got, err, pa)
	}
	if got, err := x.Latest("", ""); got != pb || err != nil {
		t.Errorf("Latest = %q, %v; want %s", got, err, pb)
	}
	if got, err := x.Latest("/a", ""); got != pa || err != nil {
		t.Errorf("Latest(/a) = %q, %v; want %s", got, err, pa)
	}
	if r := row(t, x, ida); r != before[0] {
		t.Errorf("the row changed: %+v, was %+v", r, before[0])
	}

	// Built again from the compressed files: the same rows.
	if err := os.Remove(Path(dir)); err != nil {
		t.Fatal(err)
	}
	x, o := open(t, dir)
	if o.Files != 2 || o.Failed != 0 {
		t.Errorf("built from %d files, %d failed; want 2, 0", o.Files, o.Failed)
	}
	for _, want := range before {
		if r := row(t, x, want.ID); r != want {
			t.Errorf("built from the .gz: %+v, want %+v", r, want)
		}
	}

	// Resumed, and run in /c: its file is put back, and read again.
	s, err := rollout.Open(pa, rollout.LockDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := rollout.Resume(s, rollout.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Append(turn("2", "/c", "gpt-6-luna", "c", 1)...); err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Latest("/c", ""); got != pa || err != nil {
		t.Errorf("Latest(/c) = %q, %v; want %s", got, err, pa)
	}
	if r := row(t, x, ida); r.Cwd != "/c" || r.Offset != size(t, pa) {
		t.Errorf("row after the resume = %+v", r)
	}
}
