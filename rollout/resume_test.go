package rollout

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// written writes a session's file the way a session does: its first line,
// then the lines, and closes it. It returns the file's path.
func written(t *testing.T, dir string, m SessionMeta, items ...Item) string {
	t.Helper()
	r, err := New(dir, m, Options{Now: clock()})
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

// TestLoad: every line comes back, in order, the first one too; Meta is
// what the first line says.
func TestLoad(t *testing.T) {
	path := written(t, t.TempDir(), meta(), message("hi"), message("hello"))
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Meta != withStamp(meta(), s.Meta.Timestamp) || s.Path != path {
		t.Errorf("Meta = %+v, Path = %s", s.Meta, s.Path)
	}
	var types []string
	for i, l := range s.Lines {
		types = append(types, l.Type)
		if l.Ordinal != uint64(i) {
			t.Errorf("line %d has ordinal %d", i, l.Ordinal)
		}
	}
	if got := strings.Join(types, " "); got != "session_meta response_item response_item" || s.Skipped != 0 {
		t.Errorf("lines %s, %d skipped", got, s.Skipped)
	}
	if !strings.Contains(string(s.Lines[2].Payload), `"hello"`) {
		t.Errorf("last line %s", s.Lines[2].Payload)
	}
}

func withStamp(m SessionMeta, stamp string) SessionMeta {
	m.SessionID, m.Timestamp = m.ID, stamp
	return m
}

// TestLoadSkips: a line that cannot be read is skipped and counted, the
// rest come back: half a line at the end, a line that is JSON but no line
// of a file. Codex skips them too (load_rollout_items).
func TestLoadSkips(t *testing.T) {
	path := written(t, t.TempDir(), meta(), message("one"), message("two"))
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"weird":true}` + "\n\n" + `{"timestamp":"2026-12-23T08:00:00.010Z","ordinal":3,"type":"response_it`)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Lines) != 3 || s.Skipped != 2 {
		t.Errorf("%d lines, %d skipped; want 3 and 2", len(s.Lines), s.Skipped)
	}
}

// TestLoadRefuses: no session in the file, nothing to go on with: an
// empty file (Codex: "empty session file"), one whose lines have no
// session_meta, one that is not there.
func TestLoadRefuses(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.jsonl")
	noMeta := filepath.Join(dir, "no-meta.jsonl")
	if err := os.WriteFile(empty, []byte("\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noMeta, []byte(`{"timestamp":"t","ordinal":0,"type":"response_item","payload":{}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(empty); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty file: %v, want ErrEmpty", err)
	}
	if _, err := Load(noMeta); err == nil || !strings.Contains(err.Error(), "no session_meta") {
		t.Errorf("no session_meta: %v", err)
	}
	if _, err := Load(filepath.Join(dir, "gone.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
}

// TestResume: the Recorder of a file read back writes at its end at once,
// with no second session_meta, numbering on from its last line.
func TestResume(t *testing.T) {
	path := written(t, t.TempDir(), meta(), message("one"), message("two"))
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Resume(s, Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	if r.Path() != path {
		t.Errorf("Path() = %s, want %s", r.Path(), path)
	}
	if err := r.Append(message("three")); err != nil {
		t.Fatal(err)
	}
	got := lines(t, path) // written already, before Close
	if len(got) != 4 || got[3].Ordinal != 3 || got[3].Type != ResponseItemLine {
		t.Fatalf("after Append: %d lines, the last %+v", len(got), got[len(got)-1])
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	metas := 0
	for _, l := range lines(t, path) {
		if l.Type == SessionMetaLine {
			metas++
		}
	}
	if metas != 1 {
		t.Errorf("%d session_meta lines, want 1", metas)
	}
}

// TestResumeAfterHalfLine: a file that ends in half a line: Load skips
// it, and the Recorder ends it with a newline before its first line,
// which gets the number after the last whole one. The next Load reads
// every line but the half one.
func TestResumeAfterHalfLine(t *testing.T) {
	path := written(t, t.TempDir(), meta(), message("one"))
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(`{"timestamp":"2026-12-23T08:00:00.010Z","ordinal":2,"type":"respo`)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Resume(s, Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Append(message("two")); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	last := again.Lines[len(again.Lines)-1]
	if len(again.Lines) != 3 || again.Skipped != 1 || last.Ordinal != 2 || !strings.Contains(string(last.Payload), `"two"`) {
		t.Errorf("%d lines, %d skipped, last %+v", len(again.Lines), again.Skipped, last)
	}
}

// TestCwd: where the session last ran is the cwd of the last line that
// names one, else its session_meta's.
func TestCwd(t *testing.T) {
	dir := t.TempDir()
	path := written(t, dir, meta(), message("hi"))
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Cwd() != "/work" {
		t.Errorf("Cwd() = %s, want the session_meta's /work", s.Cwd())
	}
	path = written(t, dir, SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000002", Cwd: "/work"},
		Item{TurnContextLine, map[string]string{"turn_id": "1", "cwd": "/work/a", "model": "m"}},
		Item{EventMsgLine, map[string]any{"type": "thread_settings_applied", "thread_settings": map[string]string{"model": "m", "cwd": "/work/b"}}},
		Item{EventMsgLine, map[string]string{"type": "task_complete", "turn_id": "1"}})
	if s, err = Load(path); err != nil {
		t.Fatal(err)
	}
	if s.Cwd() != "/work/b" {
		t.Errorf("Cwd() = %s, want the last one named, /work/b", s.Cwd())
	}
}

// TestFind: the file of a session id, from the name New gives it; "" for
// an id no file has; an id with a path or a pattern in it is an error.
func TestFind(t *testing.T) {
	dir := t.TempDir()
	path := written(t, dir, meta(), message("hi"))
	if got, err := Find(dir, meta().ID); err != nil || got != path {
		t.Errorf("Find = %q, %v; want %s", got, err, path)
	}
	if IDFromPath(path) != meta().ID {
		t.Errorf("IDFromPath = %q", IDFromPath(path))
	}
	if got, err := Find(dir, "019b4a2e-0000-7000-8000-00000000ffff"); err != nil || got != "" {
		t.Errorf("Find(unknown) = %q, %v", got, err)
	}
	for _, id := range []string{"", "*", "../x"} {
		if _, err := Find(dir, id); err == nil {
			t.Errorf("Find(%q): no error", id)
		}
	}
}

// TestLatest: the file written to last; with a cwd, the last of a session
// that ran there; with a provider, the last that asked it. No file, or none
// that fits: "". A file that cannot be read back fits none.
func TestLatest(t *testing.T) {
	dir := t.TempDir()
	if got, err := Latest(filepath.Join(dir, "none"), "", ""); err != nil || got != "" {
		t.Errorf("no folder: %q, %v", got, err)
	}
	a := written(t, dir, SessionMeta{ID: "019b4a2e-0000-7000-8000-00000000000a", Cwd: "/work/a",
		ModelProvider: "openai"}, message("a"))
	b := written(t, dir, SessionMeta{ID: "019b4a2e-0000-7000-8000-00000000000b", Cwd: "/work/b",
		ModelProvider: "ollama"}, message("b"))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(a, old, old); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ cwd, provider, want string }{
		{"", "", b}, {"/work/a", "", a}, {"/work/b", "", b}, {"/elsewhere", "", ""},
		{"", "openai", a}, {"/work/b", "openai", ""},
	} {
		if got, err := Latest(dir, c.cwd, c.provider); err != nil || got != c.want {
			t.Errorf("Latest(%q, %q) = %q, %v; want %q", c.cwd, c.provider, got, err, c.want)
		}
	}
	// a is written to now: it is the latest.
	if err := os.Chtimes(a, time.Now().Add(time.Hour), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := Latest(dir, "", ""); got != a {
		t.Errorf("Latest after a write = %q, want %s", got, a)
	}
	// An empty file, the newest: not one to go on with.
	empty := filepath.Join(filepath.Dir(a), "rollout-2026-12-23T17-00-00-019b4a2e-0000-7000-8000-00000000000c.jsonl")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(empty, time.Now().Add(2*time.Hour), time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := Latest(dir, "", ""); got != a {
		t.Errorf("Latest with an empty file newest = %q, want %s", got, a)
	}
}
