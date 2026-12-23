package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

const forkID = "019b4a2e-0000-7000-8000-000000000002"

// forked writes the file of a session forked at base, with its own lines
// after its first; it returns the file's path.
func forked(t *testing.T, dir, id string, base HistoryPosition, items ...Item) string {
	t.Helper()
	m := meta()
	m.ID, m.ForkedFromID, m.HistoryBase = id, base.ThreadID, &base
	return written(t, dir, m, items...)
}

// history is the lines, each as its type's first letters and its text, if
// it has one: "meta 1", "msg hi"...
func history(ls []Line) string {
	var out []string
	for _, l := range ls {
		var p struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		}
		_ = json.Unmarshal(l.Payload, &p)
		switch l.Type {
		case SessionMetaLine:
			out = append(out, "meta "+p.ID[len(p.ID)-1:])
		default:
			out = append(out, "msg "+p.Text)
		}
	}
	return strings.Join(out, ", ")
}

// TestForkHistory: a fork's file points at the first lines of another;
// read back, it has those, then its own, numbered on with no gap. What
// the other file gets later is not the fork's.
func TestForkHistory(t *testing.T) {
	dir := t.TempDir()
	parent := written(t, dir, meta(), message("one"), message("two"), message("three"))
	p, err := Load(parent)
	if err != nil {
		t.Fatal(err)
	}
	base := After(p.Lines[2]) // the first line, "one", "two"
	if base.ThreadID != meta().ID || base.EndOrdinalExclusive != 3 || base.EndByteOffset != p.Lines[2].End {
		t.Fatalf("After = %+v", base)
	}
	child := forked(t, dir, forkID, base, message("four"))
	// The parent goes on: none of it is the fork's.
	r, err := Resume(p, Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Append(message("later")); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()

	s, err := LoadHistory(child, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := history(s.Lines); got != "meta 1, msg one, msg two, meta 2, msg four" || s.Inherited != 3 {
		t.Errorf("history %s, %d inherited", got, s.Inherited)
	}
	for i, l := range s.Lines {
		if l.Ordinal != uint64(i) {
			t.Errorf("line %d is numbered %d", i, l.Ordinal)
		}
	}
	if s.Meta.ID != forkID || s.Meta.HistoryBase == nil || *s.Meta.HistoryBase != base || s.Path != child {
		t.Errorf("Meta %+v, Path %s", s.Meta, s.Path)
	}
	own, err := Load(child)
	if err != nil {
		t.Fatal(err)
	}
	if got := history(own.Lines); got != "meta 2, msg four" || own.Lines[0].Ordinal != 3 || own.Inherited != 0 {
		t.Errorf("the fork's own file: %s, first numbered %d", got, own.Lines[0].Ordinal)
	}
	// Written on, the fork numbers on from its last line.
	saved, err := LoadHistory(child, dir)
	if err != nil {
		t.Fatal(err)
	}
	w, err := Resume(saved, Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Append(message("five")); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if ls := lines(t, child); ls[len(ls)-1].Ordinal != 5 {
		t.Errorf("the fork's next line is numbered %d", ls[len(ls)-1].Ordinal)
	}
}

// TestForkChain: a fork of a fork reads three files, oldest first.
func TestForkChain(t *testing.T) {
	dir := t.TempDir()
	p, err := Load(written(t, dir, meta(), message("one"), message("two")))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(forked(t, dir, forkID, After(p.Lines[1]), message("three"), message("four")))
	if err != nil {
		t.Fatal(err)
	}
	grand := forked(t, dir, "019b4a2e-0000-7000-8000-000000000003", After(c.Lines[1]), message("five"))
	s, err := LoadHistory(grand, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := history(s.Lines); got != "meta 1, msg one, meta 2, msg three, meta 3, msg five" || s.Inherited != 4 {
		t.Errorf("history %s, %d inherited", got, s.Inherited)
	}
	for i, l := range s.Lines {
		if l.Ordinal != uint64(i) {
			t.Errorf("line %d is numbered %d", i, l.Ordinal)
		}
	}
}

// TestForkFromArchivedOrCompressed: the file forked from is found in the
// archived folder, and read through its compressed copy: the bytes, once
// decompressed, are the same.
func TestForkFromArchivedOrCompressed(t *testing.T) {
	dir := t.TempDir()
	parent := written(t, dir, meta(), message("one"), message("two"))
	p, err := Load(parent)
	if err != nil {
		t.Fatal(err)
	}
	child := forked(t, dir, forkID, After(p.Lines[1]), message("three"))
	if _, _, err := Move(parent, ArchivedDir(dir)); err != nil {
		t.Fatal(err)
	}
	rep, err := Compress(context.Background(), ArchivedDir(dir), CompressOptions{Now: func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }})
	if err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	s, err := LoadHistory(child, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := history(s.Lines); got != "meta 1, msg one, meta 2, msg three" {
		t.Errorf("history %s", got)
	}
}

// TestForkBroken: what a fork points at must be there, as it was.
func TestForkBroken(t *testing.T) {
	setup := func(t *testing.T) (dir, parent, child string, base HistoryPosition) {
		dir = t.TempDir()
		parent = written(t, dir, meta(), message("one"), message("two"))
		p, err := Load(parent)
		if err != nil {
			t.Fatal(err)
		}
		base = After(p.Lines[2])
		return dir, parent, forked(t, dir, forkID, base, message("three")), base
	}
	broken := func(t *testing.T, child, dir, want string) {
		t.Helper()
		_, err := LoadHistory(child, dir)
		if !errors.Is(err, ErrBroken) || !strings.Contains(err.Error(), want) {
			t.Errorf("LoadHistory: %v, want ErrBroken: …%s…", err, want)
		}
	}
	t.Run("gone", func(t *testing.T) {
		dir, parent, child, _ := setup(t)
		if err := os.Remove(parent); err != nil {
			t.Fatal(err)
		}
		broken(t, child, dir, "whose file is not there")
	})
	t.Run("shorter", func(t *testing.T) {
		dir, parent, child, base := setup(t)
		if err := os.Truncate(parent, int64(base.EndByteOffset)-10); err != nil {
			t.Fatal(err)
		}
		broken(t, child, dir, "the fork took")
	})
	t.Run("midline", func(t *testing.T) {
		dir, _, _, base := setup(t)
		base.EndByteOffset -= 5 // inside "two"
		child := forked(t, dir, "019b4a2e-0000-7000-8000-000000000004", base)
		broken(t, child, dir, "is not line 2")
	})
	t.Run("cycle", func(t *testing.T) {
		dir := t.TempDir()
		self := forked(t, dir, forkID, HistoryPosition{ThreadID: forkID})
		broken(t, self, dir, "cycle detected")
	})
}
