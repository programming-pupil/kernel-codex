package threadstore_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// local is a Local of a new sessions folder, with an index if indexed.
func local(t *testing.T, indexed bool) (*threadstore.Local, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sessions")
	var o threadstore.LocalOptions
	if indexed {
		x, _, err := state.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		o.Index = x
	}
	l, err := threadstore.NewLocal(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return l, dir
}

// kept makes a session in l, kept, and returns its id and file.
func kept(t *testing.T, l *threadstore.Local) (string, string) {
	t.Helper()
	id := ids.NewV7()
	th, err := l.Create(storetest.Meta(id))
	if err == nil {
		err = th.Append(storetest.Item(1))
	}
	if err == nil {
		err = th.Persist()
	}
	if err == nil {
		err = th.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return id, th.Path()
}

// TestArchiveFiles: the file goes into archived_sessions as it is named,
// and back into the folder of its day, its time now.
func TestArchiveFiles(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		l, dir := local(t, indexed)
		id, path := kept(t, l)
		if err := l.Archive(id); err != nil {
			t.Fatal(err)
		}
		archived := filepath.Join(filepath.Dir(dir), "archived_sessions", filepath.Base(path))
		if _, err := os.Stat(archived); err != nil {
			t.Errorf("indexed %v: archived: %v", indexed, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("indexed %v: the file is still in the sessions folder: %v", indexed, err)
		}
		before := time.Now()
		if err := l.Unarchive(id); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil || info.ModTime().Before(before.Add(-time.Second)) {
			t.Errorf("indexed %v: unarchived: %v, %v; want it back, its time now", indexed, info, err)
		}
	}
}

// TestArchiveIndexBuiltAgain: where the file is says it is archived: the
// index built again from the files knows it.
func TestArchiveIndexBuiltAgain(t *testing.T) {
	l, dir := local(t, true)
	a, _ := kept(t, l)
	b, _ := kept(t, l)
	if err := l.Archive(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(state.Path(dir)); err != nil {
		t.Fatal(err)
	}
	x, o, err := state.Open(dir)
	if err != nil || !o.Built {
		t.Fatalf("Open = %+v, %v; want built", o, err)
	}
	l2, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: x})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		archived bool
		want     string
	}{{false, b}, {true, a}} {
		page, err := l2.List(threadstore.ListParams{Archived: c.archived})
		if got := storetest.IDs(page); err != nil || len(got) != 1 || got[0] != c.want {
			t.Errorf("archived %v: %q, %v; want %s", c.archived, got, err, c.want)
		}
	}
}

// TestArchiveCompressed: a compressed file (Lesson 43) is archived and
// unarchived as it is.
func TestArchiveCompressed(t *testing.T) {
	l, dir := local(t, true)
	id, path := kept(t, l)
	later := func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }
	if rep, err := rollout.Compress(context.Background(), dir, rollout.CompressOptions{Now: later}); err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	if err := l.Archive(id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(rollout.ArchivedDir(dir), filepath.Base(path)+rollout.CompressedExt)); err != nil {
		t.Errorf("archived: %v", err)
	}
	if err := l.Unarchive(id); err != nil {
		t.Fatal(err)
	}
	saved, err := l.Load(id)
	if err != nil || len(saved.Lines) != 2 {
		t.Errorf("Load = %v; want its two lines", err)
	}
}

// TestArchiveThereAlready: a file of the same name in the archived folder
// is not replaced: nothing is moved.
func TestArchiveThereAlready(t *testing.T) {
	l, dir := local(t, true)
	id, path := kept(t, l)
	other := filepath.Join(rollout.ArchivedDir(dir), filepath.Base(path))
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.Archive(id); err == nil || !strings.Contains(err.Error(), "is there already") {
		t.Errorf("Archive = %v, want it refused", err)
	}
	if b, _ := os.ReadFile(other); string(b) != "kept\n" {
		t.Errorf("the file there: %q", b)
	}
	if _, err := l.Load(id); err != nil {
		t.Errorf("Load after: %v, want the session where it was", err)
	}
}
