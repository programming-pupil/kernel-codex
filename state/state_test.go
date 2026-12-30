package state

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// session writes a session's file below dir, the sessions folder, as a
// session does: its first line, then lines, all persisted. It returns
// the file's path and the session's id.
func session(t *testing.T, dir, cwd string, lines ...rollout.Item) (string, string) {
	t.Helper()
	id := ids.NewV7()
	rec, err := rollout.New(dir, rollout.SessionMeta{ID: id, Cwd: cwd, Originator: "kcodex",
		CLIVersion: "0.42.0", Source: "exec", ModelProvider: "openai"}, rollout.Options{})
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
	return rec.Path(), id
}

// turn is the lines of a turn: its settings, the user's message, the
// reply's usage.
func turn(id, cwd, model, text string, tokens int) []rollout.Item {
	return []rollout.Item{
		{Type: rollout.EventMsgLine, Payload: map[string]any{"type": "task_started", "turn_id": id}},
		{Type: rollout.TurnContextLine, Payload: map[string]any{"turn_id": id, "cwd": cwd, "model": model, "effort": "low"}},
		{Type: rollout.ResponseItemLine, Payload: codexapi.UserMessage(text)},
		{Type: rollout.EventMsgLine, Payload: map[string]any{"type": "token_count",
			"info": map[string]any{"last_token_usage": map[string]any{"input_tokens": tokens, "total_tokens": tokens}}}},
		{Type: rollout.EventMsgLine, Payload: map[string]any{"type": "task_complete", "turn_id": id}},
	}
}

// appendText appends s to the file at path, as it is.
func appendText(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func size(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func row(t *testing.T, x *Index, id string) Row {
	t.Helper()
	rows, err := x.Rows()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no row of session %s in %v", id, rows)
	return Row{}
}

func open(t *testing.T, dir string) (*Index, Opened) {
	t.Helper()
	x, o, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return x, o
}

// TestOpenBuilds: with no index, Open builds it from the files; the next
// Open reads it.
func TestOpenBuilds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	p1, id1 := session(t, dir, "/w/a", turn("1", "/w/a", "gpt-6-luna", "first", 10)...)
	_, id2 := session(t, dir, "/w/b", turn("1", "/w/c", "gpt-6-luna", "second", 20)...)
	if err := os.WriteFile(filepath.Join(filepath.Dir(p1), "rollout-2026-12-23T16-00-00-"+ids.NewV7()+".jsonl"), nil, 0o600); err != nil {
		t.Fatal(err) // an empty file: no session in it
	}

	x, o := open(t, dir)
	if !o.Built || o.Files != 3 || o.Failed != 1 || o.Backup != "" {
		t.Fatalf("Open = %+v, want built from 3 files, 1 failed", o)
	}
	if x.Path() != filepath.Join(filepath.Dir(dir), FileName) {
		t.Errorf("Path = %s", x.Path())
	}
	if r := row(t, x, id1); r.Title != "first" || r.Cwd != "/w/a" || r.TokensUsed != 10 || r.Offset != size(t, p1) {
		t.Errorf("row 1 = %+v", r)
	}
	if r := row(t, x, id2); r.Title != "second" || r.Cwd != "/w/c" {
		t.Errorf("row 2 = %+v, want the cwd of its last turn", r)
	}

	_, o = open(t, dir)
	if o.Built {
		t.Errorf("Open again = %+v, want the index read, not built", o)
	}
}

// TestOpenDamaged: an index Open cannot read is moved aside, kept, and
// built again from the files.
func TestOpenDamaged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	_, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hello", 5)...)
	garbage := []byte("{\"threads\":[{\"id\":\"half")
	if err := os.WriteFile(Path(dir), garbage, 0o600); err != nil {
		t.Fatal(err)
	}

	x, o := open(t, dir)
	if !o.Built || o.Backup == "" {
		t.Fatalf("Open = %+v, want the index moved aside and built again", o)
	}
	if b, err := os.ReadFile(o.Backup); err != nil || string(b) != string(garbage) {
		t.Errorf("backup %s = %q, %v; want what was there", o.Backup, b, err)
	}
	if rel, _ := filepath.Rel(filepath.Dir(dir), o.Backup); !strings.HasPrefix(rel, BackupSubDir+string(filepath.Separator)) {
		t.Errorf("backup at %s, want below %s", o.Backup, BackupSubDir)
	}
	if r := row(t, x, id); r.Title != "hello" {
		t.Errorf("row = %+v", r)
	}
}

// TestSyncWholeLines: Sync reads up to the last whole line; half a line,
// one a writer is in the middle of, waits for the next Sync, whole.
func TestSyncWholeLines(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	path, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hello", 5)...)
	x, _ := open(t, dir)
	whole := size(t, path)

	line := `{"timestamp":"2026-12-23T08:00:00.000Z","ordinal":6,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":7,"total_tokens":7}}}}` + "\n"
	appendText(t, path, line[:40]) // the writer is in the middle of it
	if err := x.Sync(path); err != nil {
		t.Fatal(err)
	}
	if r := row(t, x, id); r.Offset != whole || r.TokensUsed != 5 || r.Skipped != 0 {
		t.Fatalf("half a line: row = %+v, want offset %d, 5 tokens, none skipped", r, whole)
	}
	appendText(t, path, line[40:]) // and is done with it
	if err := x.Sync(path); err != nil {
		t.Fatal(err)
	}
	if r := row(t, x, id); r.Offset != size(t, path) || r.TokensUsed != 12 || r.Skipped != 0 {
		t.Errorf("whole: row = %+v, want offset %d, 12 tokens, none skipped", r, size(t, path))
	}
}

// TestSyncSkipsBadLines: a line that cannot be read is skipped and
// counted; the lines after it count.
func TestSyncSkipsBadLines(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	path, id := session(t, dir, "/w")
	appendText(t, path, "not json\n")
	x, _ := open(t, dir)
	rec, err := rollout.Resume(&rollout.Saved{Path: path, Meta: rollout.SessionMeta{ID: id}}, rollout.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Append(turn("1", "/v", "gpt-6-luna", "after", 3)...); err != nil {
		t.Fatal(err)
	}
	rec.Close()
	if err := x.Sync(path); err != nil {
		t.Fatal(err)
	}
	if r := row(t, x, id); r.Skipped != 1 || r.Title != "after" || r.Cwd != "/v" || r.TokensUsed != 3 {
		t.Errorf("row = %+v, want 1 skipped, the turn after it read", r)
	}
}

// TestSyncSettings: the row has the last settings: of a turn, or set
// since.
func TestSyncSettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	lines := append(turn("1", "/w", "gpt-6-luna", "hello", 5), rollout.Item{Type: rollout.EventMsgLine,
		Payload: map[string]any{"type": "thread_settings_applied", "thread_settings": map[string]any{
			"model": "gpt-6-sol", "reasoning_effort": "high", "cwd": "/x"}}})
	path, id := session(t, dir, "/w", lines...)
	x, _ := open(t, dir)
	r := row(t, x, id)
	want := Row{ID: id, RolloutPath: path, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Source: "exec", ModelProvider: "openai", Cwd: "/x", Title: "hello", Model: "gpt-6-sol",
		ReasoningEffort: "high", TokensUsed: 5, CLIVersion: "0.42.0", Originator: "kcodex", Offset: size(t, path)}
	if r != want || r.CreatedAt == "" {
		t.Errorf("row = %+v\nwant  %+v", r, want)
	}
}

// TestSyncAnotherFile: a file shorter than what was read of it, or with
// another session's first line, is read again from the start: here it
// is no file of the session's, and the row stays as it was.
func TestSyncAnotherFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	path, id := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "long first message", 50)...)
	x, _ := open(t, dir)

	other, _ := session(t, dir, "/o", turn("1", "/o", "gpt-6-luna", "other", 1)...)
	b, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil { // shorter, and not id's
		t.Fatal(err)
	}
	if err := x.Sync(path); err == nil {
		t.Errorf("Sync of a file named for %s holding another session: no error", id)
	}

	// Shorter than what was read: read again, all of it.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.Sync(path); err == nil {
		t.Errorf("Sync of an empty file: no error")
	}
	if r := row(t, x, id); r.Title != "long first message" {
		t.Errorf("row = %+v, want it as it was: Sync failed", r)
	}
}

// TestSyncAtOnce: processes that change the index at once each keep their
// change. Each Index here stands for another process: its own mutex, the
// flock alone between them.
func TestSyncAtOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	const procs, each = 4, 25
	var paths [procs][]string
	for p := range procs {
		for range each {
			path, _ := session(t, dir, "/w", turn("1", "/w", "gpt-6-luna", "hi", 1)...)
			paths[p] = append(paths[p], path)
		}
	}
	// An index with no row yet: built from no file.
	empty := filepath.Join(t.TempDir(), "sessions")
	x0, _ := open(t, empty)
	if err := os.Rename(x0.Path(), Path(dir)); err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, procs*each)
	for p := range procs {
		x, o := open(t, dir)
		if o.Built {
			t.Fatal("the empty index was built again")
		}
		wg.Go(func() {
			<-start
			for _, path := range paths[p] {
				if err := x.Sync(path); err != nil {
					errs <- err
				}
			}
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	x, _ := open(t, dir)
	rows, err := x.Rows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != procs*each {
		t.Errorf("%d rows, want %d: changes made at once were lost", len(rows), procs*each)
	}
}

// TestSyncNoFile: a file that is not there is an error, and changes
// nothing.
func TestSyncNoFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	x, _ := open(t, dir)
	path := filepath.Join(dir, "2026", "12", "23", fmt.Sprintf("rollout-2026-12-23T16-00-00-%s.jsonl", ids.NewV7()))
	if err := x.Sync(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Sync = %v, want no such file", err)
	}
	if rows, _ := x.Rows(); len(rows) != 0 {
		t.Errorf("rows = %v", rows)
	}
}

// TestTitleOfPictures: a title is what the user said: not the labels
// around a picture, nor its base64. A message of pictures alone is
// "[Image]"; the next message changes nothing. Lesson 60.
func TestTitleOfPictures(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	said := func(in userinput.Input) rollout.Item {
		return rollout.Item{Type: rollout.ResponseItemLine, Payload: in.Message()}
	}
	pic := userinput.Part{Path: "chart.png", Image: b.Bytes()}
	for _, tt := range []struct {
		in   userinput.Input
		want string
	}{
		{userinput.Input{pic, userinput.Text("红的是哪天？")}, "红的是哪天？"},
		{userinput.Input{pic, pic}, "[Image]"},
		{userinput.Words("<image name=[Image #1]> 是什么？"), "<image name=[Image #1]> 是什么？"},
	} {
		dir := filepath.Join(t.TempDir(), "sessions")
		_, id := session(t, dir, "/w", said(tt.in), said(userinput.Words("第二句")))
		x, _ := open(t, dir)
		if r := row(t, x, id); r.Title != tt.want {
			t.Errorf("title %q, want %q", r.Title, tt.want)
		}
	}
}
