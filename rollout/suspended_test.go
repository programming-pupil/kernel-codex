package rollout

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Lesson 40: the note of a turn suspended.

const suspendedID = "019b4a2e-0000-7000-8000-000000000040"

// names lists the files in dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// TestSuspended: a note is written whole, under the session's id, with
// no file left beside it; a second one takes its place. Taken, it is
// gone: a second Take finds none.
func TestSuspended(t *testing.T) {
	home := t.TempDir()
	dir := SuspendedDir(filepath.Join(home, SubDir))
	if want := filepath.Join(home, SuspendedSubDir); dir != want {
		t.Fatalf("SuspendedDir = %s, want %s", dir, want)
	}
	at := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	for _, turn := range []string{"1", "3"} {
		if err := SaveSuspended(dir, Suspended{ThreadID: suspendedID, TurnID: turn, SuspendedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if got := names(t, dir); !slices.Equal(got, []string{suspendedID + ".json"}) {
		t.Fatalf("files: %q, want the note alone", got)
	}
	n, ok, err := TakeSuspended(dir, suspendedID)
	if err != nil || !ok || n != (Suspended{ThreadID: suspendedID, TurnID: "3", SuspendedAt: at}) {
		t.Fatalf("TakeSuspended = %+v, %v, %v; want turn 3, the last note", n, ok, err)
	}
	if got := names(t, dir); len(got) != 0 {
		t.Fatalf("files after Take: %q, want none", got)
	}
	if _, ok, err := TakeSuspended(dir, suspendedID); ok || err != nil {
		t.Fatalf("second TakeSuspended: %v, %v; want none", ok, err)
	}
	if _, ok, err := TakeSuspended(filepath.Join(home, "nowhere"), suspendedID); ok || err != nil {
		t.Fatalf("TakeSuspended, no folder: %v, %v; want none", ok, err)
	}
}

// TestSuspendedBroken: a note that cannot be read, or is another
// session's, is an error, and it is removed all the same: the next
// process does not trip over it again. Ids that are not session ids are
// refused before any file is touched.
func TestSuspendedBroken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, suspendedID+".json")
	for name, body := range map[string]string{
		"cut short":         `{"thread_id":"019b4a2e-0000-7000-8000-0000`,
		"another session's": `{"thread_id":"019b4a2e-0000-7000-8000-000000000039","turn_id":"1"}`,
		"no turn":           `{"thread_id":"` + suspendedID + `"}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := TakeSuspended(dir, suspendedID); ok || err == nil {
			t.Errorf("%s: TakeSuspended: %v, %v; want an error", name, ok, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: the note is still there: %v", name, err)
		}
	}
	for _, id := range []string{"", "../" + suspendedID[3:]} {
		if err := SaveSuspended(dir, Suspended{ThreadID: id, TurnID: "1"}); err == nil || !strings.Contains(err.Error(), "no session id") {
			t.Errorf("SaveSuspended(%q): %v, want refused", id, err)
		}
		if _, _, err := TakeSuspended(dir, id); err == nil {
			t.Errorf("TakeSuspended(%q): no error", id)
		}
	}
	if err := SaveSuspended(dir, Suspended{ThreadID: suspendedID}); err == nil {
		t.Error("SaveSuspended with no turn: no error")
	}
	if got := names(t, dir); len(got) != 0 {
		t.Errorf("files: %q, want none", got)
	}
}
