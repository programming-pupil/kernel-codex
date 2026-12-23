package state

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// touch sets when the file at path was last written to: n minutes after
// a time of the test's, so which session was written to last is known.
func touch(t *testing.T, path string, n int) {
	t.Helper()
	at := time.Date(2026, 12, 23, 16, n, 0, 0, time.UTC)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// cwdLine is a turn_context line that ran in cwd, as a kcodex writes it.
func cwdLine(cwd string) string {
	return `{"timestamp":"2026-12-23T16:30:00.000Z","ordinal":99,"type":"turn_context","payload":{"turn_id":"9","cwd":"` + cwd + `","model":"gpt-6-luna","effort":"low"}}` + "\n"
}

func hasRow(t *testing.T, x *Index, id string) bool {
	t.Helper()
	rows, err := x.Rows()
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(rows, func(r Row) bool { return r.ID == id })
}

// TestFind: the row's file, if it is the session's; else what a search
// of the folder finds, and the row put right.
func TestFind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	p, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hello", 5)...)
	x, _ := open(t, dir)
	if got, err := x.Find(id); err != nil || got != p {
		t.Fatalf("Find = %q, %v; want %s", got, err, p)
	}

	// Moved: the row's file is gone; the search finds it, the row follows.
	moved := filepath.Join(dir, "2020", "01", "01", filepath.Base(p))
	if err := os.MkdirAll(filepath.Dir(moved), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p, moved); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Find(id); err != nil || got != moved {
		t.Fatalf("Find of a moved file = %q, %v; want %s", got, err, moved)
	}
	if r := row(t, x, id); r.RolloutPath != moved || r.Offset != size(t, moved) {
		t.Errorf("row = %+v, want it of the file where it is now", r)
	}

	// Removed: none, and no row.
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Find(id); err != nil || got != "" {
		t.Fatalf("Find of a removed file = %q, %v; want none", got, err)
	}
	if hasRow(t, x, id) {
		t.Errorf("the row of a removed file is still there")
	}

	// Written by a kcodex that does not keep the index: found, and indexed.
	p2, id2 := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "later", 5)...)
	if got, err := x.Find(id2); err != nil || got != p2 {
		t.Fatalf("Find of a session not indexed = %q, %v; want %s", got, err, p2)
	}
	if r := row(t, x, id2); r.Title != "later" {
		t.Errorf("row = %+v, want it read from its file", r)
	}
}

// TestLatest: what rollout.Latest says, from the index: where a session
// ran last is what its file says, and what the index does not have is
// searched for.
func TestLatest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	pa, _ := session(t, dir, "/a", turn("1", "/a", "gpt-6-luna", "a", 1)...)
	pb, idb := session(t, dir, "/b", turn("1", "/b", "gpt-6-luna", "b", 1)...)
	pc, idc := session(t, dir, "/a", turn("1", "/a", "gpt-6-luna", "c", 1)...)
	touch(t, pa, 1)
	touch(t, pb, 2)
	touch(t, pc, 3)
	x, _ := open(t, dir)
	same := func(cwd, provider, want string) {
		t.Helper()
		got, err := x.Latest(cwd, provider)
		scan, err2 := rollout.Latest(dir, cwd, provider)
		if err != nil || err2 != nil || got != want || scan != want {
			t.Errorf("Latest(%q, %q) = %q, %v; rollout.Latest %q, %v; want %q", cwd, provider, got, err, scan, err2, want)
		}
	}
	same("/a", "", pc)
	same("/b", "", pb)
	same("", "", pc)
	same("", "openai", pc)
	same("", "oss", "")
	same("/c", "", "")

	// c goes on in /b, written by a kcodex that does not keep the index:
	// the row says /a, the file /b. The file is right.
	appendText(t, pc, cwdLine("/b"))
	touch(t, pc, 4)
	same("/b", "", pc)
	same("/a", "", pa)
	if r := row(t, x, idc); r.Cwd != "/b" || r.Offset != size(t, pc) {
		t.Errorf("row of c = %+v, want it read up to date with its file", r)
	}

	// a's file is another session's now: its row fits nothing.
	b, err := os.ReadFile(pb)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pa, b, 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, pa, 1)
	same("/a", "", "")

	// b's file removed: tried, its row is dropped.
	if err := os.Remove(pb); err != nil {
		t.Fatal(err)
	}
	same("/x", "", "")
	if hasRow(t, x, idb) {
		t.Errorf("the row of a removed file is still there")
	}

	// d, written by a kcodex that does not keep the index: no row fits,
	// the folder is searched, d found and indexed.
	pd, idd := session(t, dir, "/d", turn("1", "/d", "gpt-6-luna", "d", 1)...)
	touch(t, pd, 5)
	same("/d", "", pd)
	if r := row(t, x, idd); r.Cwd != "/d" {
		t.Errorf("row of d = %+v", r)
	}
}

// TestLatestReadsOnlyChanged: a file the index has read, as it is now,
// is not read again: changed behind its back, with its size and its time
// kept, the index goes on with what it read. kcodex only ever appends to a
// session's file: each change changes its size.
func TestLatestReadsOnlyChanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	p, _ := session(t, dir, "/aa", turn("1", "/aa", "gpt-6-luna", "hello", 5)...)
	touch(t, p, 1)
	x, _ := open(t, dir)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.ReplaceAll(string(b), `"/aa"`, `"/zz"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, p, 1)
	if got, err := x.Latest("/zz", ""); err != nil || got != "" {
		t.Errorf("Latest(/zz) = %q, %v; want none: the file was not read again", got, err)
	}
	if got, err := x.Latest("/aa", ""); err != nil || got != p {
		t.Errorf("Latest(/aa) = %q, %v; want %s, as the index read it", got, err, p)
	}
	if got, _ := rollout.Latest(dir, "/zz", ""); got != p {
		t.Errorf("rollout.Latest(/zz) = %q, want %s: it reads the file", got, p)
	}
}

// TestLookupNoIndex: an index that cannot be read, or written, is no
// reason not to answer: the files are there.
func TestLookupNoIndex(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	p, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hello", 5)...)
	x, _ := open(t, dir)

	// Written to, and the index not: and it cannot be.
	appendText(t, p, cwdLine("/v"))
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })
	if got, err := x.Latest("/v", ""); err != nil || got != p {
		t.Errorf("Latest with an index not written = %q, %v; want %s", got, err, p)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}

	// Damaged since it was opened.
	if err := os.WriteFile(x.Path(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := x.Find(id); err != nil || got != p {
		t.Errorf("Find with a damaged index = %q, %v; want %s", got, err, p)
	}
	if got, err := x.Latest("/v", ""); err != nil || got != p {
		t.Errorf("Latest with a damaged index = %q, %v; want %s", got, err, p)
	}
}
