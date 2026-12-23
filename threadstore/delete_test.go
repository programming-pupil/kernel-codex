package threadstore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// TestDeleteFiles: all that is kept of a session goes, and of it alone:
// its file, compressed too, archived too; its name; the note of a turn it
// suspended; its row.
func TestDeleteFiles(t *testing.T) {
	l, dir := local(t, true)
	a, pa := kept(t, l)
	b, pb := kept(t, l)
	c, pc := kept(t, l)
	later := func() time.Time { return time.Now().Add(30 * 24 * time.Hour) }
	if _, err := rollout.Compress(context.Background(), dir, rollout.CompressOptions{Now: later}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, b, c} {
		if err := l.SetName(id, "n"); err != nil {
			t.Fatal(err)
		}
		if err := rollout.SaveSuspended(rollout.SuspendedDir(dir), rollout.Suspended{ThreadID: id, TurnID: "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Archive(c); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, c} {
		if err := l.Delete(id); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{pa, pa + ".gz", pc + ".gz", filepath.Join(rollout.ArchivedDir(dir), filepath.Base(pc)+".gz"),
		filepath.Join(rollout.SuspendedDir(dir), a+".json"), filepath.Join(rollout.SuspendedDir(dir), c+".json")} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v, want it gone", f, err)
		}
	}
	if _, err := os.Stat(pb + ".gz"); err != nil {
		t.Errorf("b's file: %v, want it kept", err)
	}
	if _, err := os.Stat(filepath.Join(rollout.SuspendedDir(dir), b+".json")); err != nil {
		t.Errorf("b's note: %v, want it kept", err)
	}
	names, err := rollout.Names(dir)
	if err != nil || len(names) != 1 || names[b] != "n" {
		t.Errorf("names = %v, %v; want b's only", names, err)
	}
	page, _ := l.List(threadstore.ListParams{})
	if len(page.Items) != 1 || page.Items[0].ID != b {
		t.Errorf("listed: %+v, want b", page.Items)
	}
}

// TestDeleteStopped: Delete stopped after any of its steps, as by a
// crash, leaves the session all there, with its name, or not listed at
// all; Delete again removes what is left.
func TestDeleteStopped(t *testing.T) {
	for _, step := range []string{"cleanup", "files", "names"} {
		t.Run(step, func(t *testing.T) {
			l, dir := local(t, true)
			id, _ := kept(t, l)
			if err := l.SetName(id, "login fix"); err != nil {
				t.Fatal(err)
			}
			crash := errors.New("crash")
			restore := threadstore.SetDeleteStep(func(s string) error {
				if s == step {
					return crash
				}
				return nil
			})
			if err := l.Delete(id); !errors.Is(err, crash) {
				t.Fatalf("Delete = %v, want it stopped after %s", err, step)
			}
			restore()

			page, err := l.List(threadstore.ListParams{})
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Items) == 1 && page.Items[0].Title() != "login fix" {
				t.Errorf("stopped after %s: listed as %q: the session is there, its name lost", step, page.Items[0].Title())
			}
			if err := l.Delete(id); err != nil && !errors.Is(err, threadstore.ErrNotFound) {
				t.Errorf("Delete again: %v", err)
			}
			b, _ := os.ReadFile(rollout.NamesPath(dir))
			page, _ = l.List(threadstore.ListParams{})
			if len(page.Items) != 0 || strings.Contains(string(b), id) {
				t.Errorf("deleted again: listed %+v, names %q; want nothing left", page.Items, b)
			}
		})
	}
}
