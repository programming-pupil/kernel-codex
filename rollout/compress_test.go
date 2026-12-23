//go:build unix

package rollout

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// cold writes a session's file with n lines after its first, in the
// sessions folder of a kcodex home of its own, and makes it look written
// to age ago. It returns the sessions folder and the file's path.
func cold(t *testing.T, m SessionMeta, n int, age time.Duration) (dir, path string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "sessions")
	items := make([]Item, n)
	for i := range items {
		items[i] = message(fmt.Sprintf("line %d: %s", i, strings.Repeat("the same words again ", 10)))
	}
	path = written(t, dir, m, items...)
	old := time.Now().Add(-age).Truncate(time.Second)
	if err := os.Chtimes(path, time.Time{}, old); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func modTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

func texts(t *testing.T, path string) []string {
	t.Helper()
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range s.Lines {
		out = append(out, string(l.Payload))
	}
	return out
}

// temps lists what Compress or decompress may leave in the file's folder.
func temps(t *testing.T, path string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".rollout-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestCompress: a cold file is replaced by its compressed copy, smaller,
// with its time of last change; one written to today is left. Load,
// Find and Latest read the session as before, by its .jsonl name.
func TestCompress(t *testing.T) {
	dir, path := cold(t, meta(), 200, 8*24*time.Hour)
	want := texts(t, path)
	wasMod := modTime(t, path)
	m := meta()
	m.ID = idB
	warm := written(t, dir, m, message("today"))

	rep, err := Compress(context.Background(), dir, CompressOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Compressed != 1 || rep.Busy+rep.Changed+rep.Failed != 0 {
		t.Fatalf("report %+v, want one file compressed", rep)
	}
	if rep.After*4 > rep.Before {
		t.Errorf("%d bytes compressed to %d: less than 4 times smaller", rep.Before, rep.After)
	}
	if exists(path) || !exists(path+CompressedExt) {
		t.Fatalf("after: .jsonl there %v, .jsonl.gz there %v", exists(path), exists(path+CompressedExt))
	}
	if got := modTime(t, path+CompressedExt); !got.Equal(wasMod) {
		t.Errorf("the copy's time of last change is %v, the file's was %v", got, wasMod)
	}
	if !exists(warm) || exists(warm+CompressedExt) {
		t.Error("the file written today was compressed")
	}
	if left := temps(t, path); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	if got := texts(t, path); !reflect.DeepEqual(got, want) {
		t.Errorf("Load by the .jsonl name: %d lines, want %d", len(got), len(want))
	}
	s, err := Load(path + CompressedExt)
	if err != nil || s.Path != path {
		t.Errorf("Load by the .gz name: Path %q, %v; want %s", s.Path, err, path)
	}
	if got, err := Find(dir, meta().ID); got != path || err != nil {
		t.Errorf("Find = %q, %v; want %s", got, err, path)
	}
	if got := IDFromPath(path + CompressedExt); got != meta().ID {
		t.Errorf("IDFromPath(.gz) = %q", got)
	}
	if err := os.Remove(warm); err != nil {
		t.Fatal(err)
	}
	if got, err := Latest(dir, "", ""); got != path || err != nil {
		t.Errorf("Latest = %q, %v; want %s", got, err, path)
	}

	again, err := Compress(context.Background(), dir, CompressOptions{})
	if err != nil || again.Compressed+again.Busy+again.Changed+again.Failed != 0 {
		t.Errorf("a second run: %+v, %v; want nothing done", again, err)
	}
}

// TestCompressedResume: a compressed session resumed: its file is put
// back, as cold as it was, before the first line is appended; then it is
// the .jsonl, with every line, the new one last, and no copy.
func TestCompressedResume(t *testing.T) {
	dir, path := cold(t, meta(), 20, 8*24*time.Hour)
	wasMod := modTime(t, path)
	want := texts(t, path)
	if _, err := Compress(context.Background(), dir, CompressOptions{}); err != nil {
		t.Fatal(err)
	}

	// Put back alone: the file is the one compressed, just as cold.
	if err := decompress(path); err != nil {
		t.Fatal(err)
	}
	if !exists(path) || exists(path+CompressedExt) || !modTime(t, path).Equal(wasMod) {
		t.Fatalf("put back: .jsonl %v, .gz %v, time %v (was %v)",
			exists(path), exists(path+CompressedExt), modTime(t, path), wasMod)
	}
	if _, err := Compress(context.Background(), dir, CompressOptions{}); err != nil {
		t.Fatal(err)
	}

	locks := LockDir(dir)
	s, err := Open(path, locks)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Resume(s, Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Append(message("after a week")); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if !exists(path) || exists(path+CompressedExt) {
		t.Fatalf("after Append: .jsonl %v, .gz %v", exists(path), exists(path+CompressedExt))
	}
	got := texts(t, path)
	if len(got) != len(want)+1 || !reflect.DeepEqual(got[:len(want)], want) ||
		!strings.Contains(got[len(want)], "after a week") {
		t.Errorf("%d lines, want the %d there were and the new one", len(got), len(want))
	}
	if left := temps(t, path); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestCompressBusy: a session with a writer is left as it is: the next
// run, once the writer has let go, compresses it.
func TestCompressBusy(t *testing.T) {
	dir, path := cold(t, meta(), 5, 8*24*time.Hour)
	s, err := Open(path, LockDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Compress(context.Background(), dir, CompressOptions{})
	if err != nil || rep.Busy != 1 || rep.Compressed != 0 {
		t.Fatalf("with a writer: %+v, %v; want it busy", rep, err)
	}
	if !exists(path) || exists(path+CompressedExt) {
		t.Fatal("a file with a writer was replaced")
	}
	s.Release()
	rep, err = Compress(context.Background(), dir, CompressOptions{})
	if err != nil || rep.Compressed != 1 {
		t.Fatalf("once let go: %+v, %v", rep, err)
	}
}

// TestCompressChanged: a line written while the copy was made: the copy
// is dropped, the file keeps the line.
func TestCompressChanged(t *testing.T) {
	dir, path := cold(t, meta(), 5, 8*24*time.Hour)
	o := CompressOptions{beforeSwap: func(path string) {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		if _, err := f.WriteString(`{"timestamp":"x","type":"event_msg","payload":{"type":"late"}}` + "\n"); err != nil {
			t.Error(err)
		}
	}}
	rep, err := Compress(context.Background(), dir, o)
	if err != nil || rep.Changed != 1 || rep.Compressed != 0 {
		t.Fatalf("%+v, %v; want it changed", rep, err)
	}
	if exists(path + CompressedExt) {
		t.Fatal("the copy of a file written to meanwhile went in")
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(b), `"late"}}`+"\n") {
		t.Errorf("the line written meanwhile is not the last: %v", err)
	}
	if left := temps(t, path); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestMaintain: one maintenance job at a time in a kcodex home: a second
// one is refused at once, Compress too; once the first is done, the next
// runs.
func TestMaintain(t *testing.T) {
	dir, _ := cold(t, meta(), 5, 8*24*time.Hour)
	err := Maintain(dir, func() error {
		if err := Maintain(dir, func() error { return nil }); !errors.Is(err, ErrMaintenance) {
			t.Errorf("a second job: %v, want ErrMaintenance", err)
		}
		rep, err := Compress(context.Background(), dir, CompressOptions{})
		if !errors.Is(err, ErrMaintenance) || rep.Compressed != 0 {
			t.Errorf("Compress meanwhile: %+v, %v; want ErrMaintenance", rep, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := Compress(context.Background(), dir, CompressOptions{}); err != nil || rep.Compressed != 1 {
		t.Errorf("after: %+v, %v", rep, err)
	}
	lockFile := filepath.Join(filepath.Dir(dir), ".tmp", MaintenanceLockFile)
	if !exists(lockFile) {
		t.Errorf("no %s", lockFile)
	}
}

// TestCompressLeftovers: a copy a run that died left behind is removed;
// a file with its copy there already is left for the reader, which reads
// the .jsonl first; a file not cold yet is left.
func TestCompressLeftovers(t *testing.T) {
	dir, path := cold(t, meta(), 5, 8*24*time.Hour)
	dead := filepath.Join(filepath.Dir(path), ".rollout-compress-123.tmp")
	if err := os.WriteFile(dead, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+CompressedExt, []byte("not this one"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := Compress(context.Background(), dir, CompressOptions{})
	if err != nil || rep.Compressed+rep.Failed != 0 {
		t.Fatalf("%+v, %v; want nothing compressed", rep, err)
	}
	if exists(dead) {
		t.Error("the dead run's copy is still there")
	}
	if got := texts(t, path); len(got) != 6 {
		t.Errorf("Load read %d lines, want the .jsonl's 6", len(got))
	}

	if err := os.Remove(path + CompressedExt); err != nil {
		t.Fatal(err)
	}
	rep, err = Compress(context.Background(), dir, CompressOptions{MinAge: 30 * 24 * time.Hour})
	if err != nil || rep.Compressed != 0 || exists(path+CompressedExt) {
		t.Errorf("8 days old, 30 to wait: %+v, %v", rep, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Compress(ctx, dir, CompressOptions{}); !errors.Is(err, context.Canceled) || exists(path+CompressedExt) {
		t.Errorf("ctx done: %v, compressed %v", err, exists(path+CompressedExt))
	}
}

// TestReadWhileSwapping: a reader reads the session again and again
// while its file is compressed and put back, over and over: every read
// gets every line.
func TestReadWhileSwapping(t *testing.T) {
	dir, path := cold(t, meta(), 50, 8*24*time.Hour)
	want := texts(t, path)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	reads := 0
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			s, err := Load(path)
			if err != nil {
				t.Errorf("read %d: %v", reads, err)
				return
			}
			if len(s.Lines) != len(want) {
				t.Errorf("read %d: %d lines, want %d", reads, len(s.Lines), len(want))
				return
			}
			reads++
		}
	}()
	for range 30 {
		if rep, err := Compress(context.Background(), dir, CompressOptions{}); err != nil || rep.Compressed != 1 {
			t.Errorf("compress: %+v, %v", rep, err)
			break
		}
		if err := decompress(path); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	wg.Wait()
	if reads == 0 {
		t.Error("no read")
	}
}

// TestResolve: neither file there: fs.ErrNotExist, once it has looked
// three times.
func TestResolve(t *testing.T) {
	defer func(w time.Duration) { resolveWait = w }(resolveWait)
	resolveWait = time.Millisecond
	path := filepath.Join(t.TempDir(), "rollout-2026-12-23T08-00-00-"+idA+".jsonl")
	if _, _, err := Resolve(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Resolve: %v", err)
	}
	if _, err := OpenRead(path + CompressedExt); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenRead: %v", err)
	}
	if err := os.WriteFile(path+CompressedExt, []byte("not gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("Load of a broken copy: no error")
	}
}

// TestResolveWaits: neither file there at the first two looks, as in the
// middle of a swap: Resolve looks a third time, and finds the one there
// by then.
func TestResolveWaits(t *testing.T) {
	defer func(w time.Duration) { resolveWait, resolveMissed = w, nil }(resolveWait)
	resolveWait = time.Millisecond
	path := filepath.Join(t.TempDir(), "rollout-2026-12-23T08-00-00-"+idA+".jsonl")
	misses := 0
	resolveMissed = func(string) {
		misses++
		if misses == 2 {
			if err := os.WriteFile(path+CompressedExt, nil, 0o600); err != nil {
				t.Error(err)
			}
		}
	}
	got, compressed, err := Resolve(path)
	if err != nil || got != path+CompressedExt || !compressed || misses != 2 {
		t.Errorf("Resolve = %q, %v, %v after %d misses; want the .gz, found at the third look", got, compressed, err, misses)
	}
}
