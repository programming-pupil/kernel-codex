package rollout

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a fake clock: each call is a millisecond after the one before.
func clock() func() time.Time {
	var mu sync.Mutex
	t := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		t = t.Add(time.Millisecond)
		return t
	}
}

func meta() SessionMeta {
	return SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000001", Cwd: "/work", Originator: "kcodex_test",
		CLIVersion: "0.1.0-dev", Source: "exec", ModelProvider: "openai"}
}

func newRecorder(t *testing.T, dir string) *Recorder {
	t.Helper()
	r, err := New(dir, meta(), Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// lines reads the file at path, a Line each.
func lines(t *testing.T, path string) []Line {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []Line
	for i, s := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		var l Line
		if err := json.Unmarshal([]byte(s), &l); err != nil {
			t.Fatalf("line %d is not JSON: %q", i+1, s)
		}
		out = append(out, l)
	}
	return out
}

func message(text string) Item {
	return Item{Type: ResponseItemLine, Payload: map[string]string{"type": "message", "text": text}}
}

// TestPath: the file goes in a folder for the day, named for the time and
// the session, as Codex names its files; New writes nothing.
func TestPath(t *testing.T) {
	dir := t.TempDir()
	r := newRecorder(t, dir)
	local := time.Date(2026, 12, 23, 8, 0, 0, int(time.Millisecond), time.UTC).Local()
	want := filepath.Join(dir, local.Format("2006/01/02"),
		"rollout-"+local.Format("2006-01-02T15-04-05")+"-019b4a2e-0000-7000-8000-000000000001.jsonl")
	if r.Path() != want {
		t.Errorf("Path() = %s, want %s", r.Path(), want)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("New wrote %d entries in the folder, want none", len(entries))
	}
}

// TestPersist: before Persist, Append only keeps the lines; Persist makes
// the file, with the session's line first, then the lines in order, each
// numbered.
func TestPersist(t *testing.T) {
	r := newRecorder(t, t.TempDir())
	if err := r.Append(message("one"), message("two")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("before Persist: Stat = %v, want no file", err)
	}
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	got := lines(t, r.Path())
	if len(got) != 3 {
		t.Fatalf("%d lines, want 3", len(got))
	}
	for i, typ := range []string{SessionMetaLine, ResponseItemLine, ResponseItemLine} {
		if got[i].Type != typ || got[i].Ordinal != uint64(i) {
			t.Errorf("line %d: %s #%d, want %s #%d", i+1, got[i].Type, got[i].Ordinal, typ, i)
		}
	}
	var m SessionMeta
	if err := json.Unmarshal(got[0].Payload, &m); err != nil {
		t.Fatal(err)
	}
	if want := meta(); m.ID != want.ID || m.SessionID != want.ID || m.Timestamp != "2026-12-23T08:00:00.001Z" {
		t.Errorf("session_meta = %+v", m)
	}
	if !strings.Contains(string(got[2].Payload), `"two"`) {
		t.Errorf("line 3 = %s, want the second message", got[2].Payload)
	}
}

// TestAppendWrites: from Persist on, a line is in the file when Append
// returns: whoever is told of it next can read it there.
func TestAppendWrites(t *testing.T) {
	r := newRecorder(t, t.TempDir())
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := r.Append(message(fmt.Sprint(i))); err != nil {
			t.Fatal(err)
		}
		if n := len(lines(t, r.Path())); n != i+2 {
			t.Fatalf("after Append %d: %d lines in the file, want %d", i, n, i+2)
		}
	}
}

// TestLineFormat: a line is timestamp, ordinal, type, payload, in that
// order, the time in UTC to the millisecond, and < > & as they are.
func TestLineFormat(t *testing.T) {
	r := newRecorder(t, t.TempDir())
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	if err := r.Append(Item{Type: EventMsgLine, Payload: map[string]string{"type": "x", "text": "<a & b>"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(r.Path())
	if err != nil {
		t.Fatal(err)
	}
	last := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")[1]
	want := `{"timestamp":"2026-12-23T08:00:00.003Z","ordinal":1,"type":"event_msg","payload":{"text":"<a & b>","type":"x"}}`
	if last != want {
		t.Errorf("line 2:\n got %s\nwant %s", last, want)
	}
}

// TestCloseUnpersisted: a session that never persisted leaves nothing, not
// even its folders.
func TestCloseUnpersisted(t *testing.T) {
	dir := t.TempDir()
	r := newRecorder(t, dir)
	if err := r.Append(message("never written")); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("%d entries in the folder, want none", len(entries))
	}
	if err := r.Append(message("late")); !errors.Is(err, ErrClosed) {
		t.Errorf("Append after Close = %v, want ErrClosed", err)
	}
}

// TestPersistFails: a folder that cannot be made fails Persist, and loses
// nothing: once it can be, Flush writes every line taken. Codex's test is
// the same (persist_reports_filesystem_error_and_retries_buffered_items):
// a file where the sessions folder should be.
func TestPersistFails(t *testing.T) {
	home := t.TempDir()
	blocker := filepath.Join(home, SubDir)
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRecorder(t, blocker)
	if err := r.Append(message("kept")); err != nil {
		t.Fatal(err)
	}
	if err := r.Persist(); err == nil {
		t.Fatal("Persist with a file in the way: no error")
	}
	if err := r.Append(message("kept too")); err == nil {
		t.Fatal("Append with a file in the way: no error")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	got := lines(t, r.Path())
	if len(got) != 3 || !strings.Contains(string(got[1].Payload), `"kept"`) || !strings.Contains(string(got[2].Payload), `"kept too"`) {
		t.Errorf("file = %d lines, want session_meta, kept, kept too", len(got))
	}
}

// TestWriteFailsOnce: the file stops taking writes; the Recorder opens it
// again and writes the line, once, before Append returns. Codex's test
// (writer_state_retries_write_error_before_reporting_flush_success) gives
// its writer a file opened for reading the same way.
func TestWriteFailsOnce(t *testing.T) {
	r := newRecorder(t, t.TempDir())
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	readOnly, err := os.Open(r.Path())
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	_ = r.f.Close()
	r.f = readOnly
	r.mu.Unlock()
	if err := r.Append(message("after the error")); err != nil {
		t.Fatalf("Append = %v, want the retry to write it", err)
	}
	got := lines(t, r.Path())
	if len(got) != 2 || got[1].Ordinal != 1 {
		t.Errorf("file = %d lines, want 2, the second #1", len(got))
	}
}

// TestHalfLine: a write that failed half-way left half a line; the file,
// opened again, gets a newline first, so the next line stands on its own.
func TestHalfLine(t *testing.T) {
	r := newRecorder(t, t.TempDir())
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	_, _ = r.f.Write([]byte(`{"timestamp":"2026-12-23T08:00:00.002Z","ordinal":1,"type":"respo`))
	r.drop() // as a failed write leaves it
	r.mu.Unlock()
	if err := r.Append(message("whole")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(r.Path())
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(rows) != 3 || !strings.HasSuffix(rows[1], `"type":"respo`) || !strings.Contains(rows[2], `"whole"`) {
		t.Fatalf("file:\n%s\nwant the half line on a line of its own, then the whole one", b)
	}
	if err := json.Unmarshal([]byte(rows[2]), new(Line)); err != nil {
		t.Errorf("the line after the half one is not JSON: %v", err)
	}
}

// TestConcurrentAppend: the loop and a turn append at once. Every line
// goes in whole, each numbered once, in the order of the file. The
// goroutines start together, many times over, to meet in Append.
func TestConcurrentAppend(t *testing.T) {
	const writers, each = 8, 50
	r := newRecorder(t, t.TempDir())
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range each {
				if err := r.Append(message(fmt.Sprintf("%d-%d", w, i))); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	got := lines(t, r.Path())
	if len(got) != 1+writers*each {
		t.Fatalf("%d lines, want %d", len(got), 1+writers*each)
	}
	for i, l := range got {
		if l.Ordinal != uint64(i) {
			t.Fatalf("line %d has ordinal %d", i+1, l.Ordinal)
		}
	}
}
