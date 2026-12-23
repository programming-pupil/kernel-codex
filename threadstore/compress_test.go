package threadstore

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestTurnsCompressed: a session whose file was compressed (Lesson 43)
// has the same pages; a cursor given before is good after, as the
// offsets are those of the file it replaced; Resume puts the file back.
func TestTurnsCompressed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	l, err := NewLocal(dir, LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := ids.NewV7()
	path := writeSession(t, dir, id, rand.New(rand.NewPCG(3, 43)))
	read := func(p TurnsParams) (*TurnPage, error) { return l.Turns(id, p) }
	want := pages(t, read, TurnsParams{Limit: 3})
	first, err := l.Turns(id, TurnsParams{Limit: 3})
	if err != nil || first.Next == "" {
		t.Fatalf("Turns = %v, %v: want a page with one after it", first, err)
	}

	week := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(path, week, week); err != nil {
		t.Fatal(err)
	}
	if rep, err := rollout.Compress(context.Background(), dir, rollout.CompressOptions{}); err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the .jsonl is still there")
	}
	if got := pages(t, read, TurnsParams{Limit: 3}); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("compressed:\n%q\nwant %q", got, want)
	}
	if got := pages(t, read, TurnsParams{Limit: 3, Cursor: first.Next}); fmt.Sprint(got) != fmt.Sprint(want[1:]) {
		t.Errorf("from the cursor given before:\n%q\nwant %q", got, want[1:])
	}

	saved, th, err := l.Resume(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := th.Append(rollout.Item{Type: rollout.EventMsgLine, Payload: map[string]string{"type": "task_started", "turn_id": "new"}}); err != nil {
		t.Fatal(err)
	}
	if err := th.Close(); err != nil {
		t.Fatal(err)
	}
	if th.Path() != path || saved.Path != path {
		t.Errorf("Path = %s, saved %s; want %s", th.Path(), saved.Path, path)
	}
	if _, err := os.Stat(path + rollout.CompressedExt); err == nil {
		t.Error("the .gz is still there after an Append")
	}
}
