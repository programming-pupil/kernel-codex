package rollout

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
)

func appendName(t *testing.T, dir, id, name string) {
	t.Helper()
	if err := AppendName(dir, id, name, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestNames: a session's name is its last; a name it had before is not
// its name; the file is Codex's, line for line.
func TestNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	a, b, c := ids.NewV7(), ids.NewV7(), ids.NewV7()
	appendName(t, dir, a, "login bug")
	appendName(t, dir, b, "release notes")
	appendName(t, dir, a, "login fix")
	appendName(t, dir, c, "release notes")

	names, err := Names(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 3 || names[a] != "login fix" || names[b] != "release notes" {
		t.Errorf("Names = %v", names)
	}
	for _, q := range []struct {
		name string
		want []string
	}{
		{"login fix", []string{a}},
		{"login bug", nil}, // a's name before
		{"release notes", []string{c, b}},
		{"Release notes", nil},
	} {
		if got, err := ByName(dir, q.name); err != nil || !slices.Equal(got, q.want) {
			t.Errorf("ByName(%q) = %v, %v; want %v", q.name, got, err, q.want)
		}
	}

	b0, err := os.ReadFile(NamesPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(b0), "\n")
	if !strings.HasPrefix(first, `{"id":"`+a+`","thread_name":"login bug","updated_at":"`) {
		t.Errorf("first line %s, want Codex's", first)
	}
	if NamesPath(dir) != filepath.Join(filepath.Dir(dir), "session_index.jsonl") {
		t.Errorf("NamesPath = %s, want beside the sessions folder", NamesPath(dir))
	}
}

// TestNamesNone: no file, no name; a line that cannot be read is passed
// by.
func TestNamesNone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if names, err := Names(dir); err != nil || len(names) != 0 {
		t.Errorf("Names with no file = %v, %v", names, err)
	}
	if err := RemoveNames(dir, ids.NewV7()); err != nil {
		t.Errorf("RemoveNames with no file: %v", err)
	}
	a := ids.NewV7()
	appendName(t, dir, a, "one")
	f, err := os.OpenFile(NamesPath(dir), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("not json\n{\"id\":\"" + a + "\",\"thread_na"); err != nil { // half a line, at the end
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if names, err := Names(dir); err != nil || names[a] != "one" {
		t.Errorf("Names = %v, %v; want the bad lines passed by", names, err)
	}
}

// TestRemoveNames: every line of the session goes, the others stay, and
// the file keeps its mode.
func TestRemoveNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	a, b := ids.NewV7(), ids.NewV7()
	appendName(t, dir, a, "one")
	appendName(t, dir, b, "two")
	appendName(t, dir, a, "three")
	if err := os.Chmod(NamesPath(dir), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := RemoveNames(dir, a); err != nil {
		t.Fatal(err)
	}
	names, err := Names(dir)
	if err != nil || len(names) != 1 || names[b] != "two" {
		t.Errorf("Names = %v, %v; want b's only", names, err)
	}
	if info, err := os.Stat(NamesPath(dir)); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, %v; want 0640 kept", info.Mode().Perm(), err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(dir), "session-index-*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// TestNamesAtOnce: names given while another session's are taken out are
// all kept: each change holds the lock. Each goroutine opens the lock
// file of its own, as another process would.
func TestNamesAtOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	gone := ids.NewV7()
	const writers, each = 4, 25
	start := make(chan struct{})
	var wg sync.WaitGroup
	kept := make([][]string, writers)
	for w := range writers {
		wg.Go(func() {
			<-start
			for range each {
				id := ids.NewV7()
				if err := AppendName(dir, id, "n", time.Now()); err != nil {
					t.Error(err)
					return
				}
				kept[w] = append(kept[w], id)
				if err := AppendName(dir, gone, "x", time.Now()); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Go(func() {
		<-start
		for range 2 * each {
			if err := RemoveNames(dir, gone); err != nil {
				t.Error(err)
				return
			}
		}
	})
	close(start)
	wg.Wait()
	names, err := Names(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kept {
		for _, id := range k {
			if names[id] != "n" {
				t.Fatalf("the name of %s was lost: %d names kept of %d", id, len(names), writers*each)
			}
		}
	}
}

// TestNamesLockWait: while another holds the lock, a change waits, and
// gives up in the end.
func TestNamesLockWait(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	defer func(w time.Duration) { namesWait = w }(namesWait)
	namesWait = 200 * time.Millisecond
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(dir), namesLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := tryLock(f, true); !ok || err != nil {
		t.Fatalf("tryLock = %v, %v", ok, err)
	}
	err = AppendName(dir, ids.NewV7(), "n", time.Now())
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for the session index lock") {
		t.Errorf("AppendName with the lock held = %v, want it to time out", err)
	}
	f.Close()
	if err := AppendName(dir, ids.NewV7(), "n", time.Now()); err != nil {
		t.Errorf("AppendName once let go: %v", err)
	}
}
