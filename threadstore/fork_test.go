package threadstore_test

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// lines counts the lines of the file at path.
func lines(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	for sc := bufio.NewScanner(f); sc.Scan(); {
		n++
	}
	return n
}

// TestForkPoints: Local forks by pointing at the source's lines: the
// fork's file has its first line alone, and says where it took them up
// to; asked to copy, it has them all after it. Read back, both are the
// same history. The source archived, and compressed, the fork still
// reads it.
func TestForkPoints(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	l, err := threadstore.NewLocal(dir, threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src := ids.NewV7()
	th, err := l.Create(storetest.Meta(src))
	if err != nil {
		t.Fatal(err)
	}
	if err := th.Persist(); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 3; n++ {
		storetest.Turn(t, th, n, "task_complete")
	}
	if err := th.Close(); err != nil {
		t.Fatal(err)
	}

	var histories [][]string
	var points string
	for _, cp := range []bool{false, true} {
		id := ids.NewV7()
		saved, fth, err := l.Fork(threadstore.ForkParams{ID: src, Meta: storetest.Meta(id), Through: "2", Copy: cp})
		if err != nil {
			t.Fatal(err)
		}
		if err := fth.Close(); err != nil {
			t.Fatal(err)
		}
		taken := 1 + 2*3 // the session_meta, two turns of three lines
		meta, err := rollout.ReadMeta(fth.Path())
		if err != nil {
			t.Fatal(err)
		}
		if cp {
			if n := lines(t, fth.Path()); n != 1+taken || meta.HistoryBase != nil || saved.Inherited != 0 {
				t.Errorf("copied: %d lines in the file, history_base %v, Inherited %d; want %d, none, 0", n, meta.HistoryBase, saved.Inherited, 1+taken)
			}
		} else {
			points = id
			b := meta.HistoryBase
			if n := lines(t, fth.Path()); n != 1 || b == nil || b.ThreadID != src || b.EndOrdinalExclusive != uint64(taken) || saved.Inherited != taken {
				t.Errorf("pointed: %d lines in the file, history_base %+v, Inherited %d; want 1, %s up to line %d, %d", n, b, saved.Inherited, src, taken, taken)
			}
		}
		histories = append(histories, storetest.History(t, saved))
	}
	if !slices.Equal(histories[0], histories[1]) {
		t.Errorf("pointed, the history is %q; copied, %q", histories[0], histories[1])
	}

	if err := l.Archive(src); err != nil {
		t.Fatal(err)
	}
	archived, err := rollout.FindArchived(dir, src)
	if err != nil || archived == "" {
		t.Fatalf("the source archived: %q, %v", archived, err)
	}
	week := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(archived, week, week); err != nil {
		t.Fatal(err)
	}
	if rep, err := rollout.Compress(context.Background(), rollout.ArchivedDir(dir), rollout.CompressOptions{}); err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	saved, err := l.Load(points)
	if err != nil {
		t.Fatalf("the fork, its source archived and compressed: %v", err)
	}
	if got := storetest.History(t, saved); !slices.Equal(got, histories[0]) {
		t.Errorf("the fork, its source archived and compressed, reads %q, want %q", got, histories[0])
	}
}
