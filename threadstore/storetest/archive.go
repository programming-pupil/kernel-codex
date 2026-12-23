package storetest

import (
	"errors"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 44: the tests of Archive and Unarchive.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"ArchiveUnarchive", archiveUnarchive},
		{"ArchiveHeld", archiveHeld},
	}...)
}

// archiveUnarchive: a session archived is listed only among the archived,
// with its name; it cannot be resumed, read back, named, archived again.
// Unarchived, it is back, all of it, first by when it was written to.
func archiveUnarchive(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	b := session(t, s, Meta(ids.NewV7()), 2)
	c := session(t, s, Meta(ids.NewV7()), 3)
	must(t, "SetName", s.SetName(b, "old work"))
	must(t, "Archive", s.Archive(b))
	wantIDs(t, "listed", list(t, s, threadstore.ListParams{}), c, a)
	got := list(t, s, threadstore.ListParams{Archived: true})
	wantIDs(t, "archived", got, b)
	if i := got.Items[0]; !i.Archived || i.Title() != "old work" {
		t.Errorf("archived: %+v, want it archived, with its name", i)
	}
	for what, err := range map[string]error{
		"Resume":  func() error { _, _, err := s.Resume(b); return err }(),
		"Load":    func() error { _, err := s.Load(b); return err }(),
		"SetName": s.SetName(b, "x"),
		"Archive": s.Archive(b),
	} {
		if !errors.Is(err, threadstore.ErrNotFound) {
			t.Errorf("%s of an archived session: %v, want ErrNotFound", what, err)
		}
	}

	time.Sleep(2 * time.Millisecond)
	must(t, "Unarchive", s.Unarchive(b))
	wantIDs(t, "by update, unarchived", list(t, s, threadstore.ListParams{Sort: threadstore.UpdatedAt}), b, c, a)
	wantIDs(t, "archived, after", list(t, s, threadstore.ListParams{Archived: true}))
	saved, err := s.Load(b)
	must(t, "Load", err)
	if want := []string{rollout.SessionMetaLine, rollout.ResponseItemLine}; len(saved.Lines) != 2 ||
		saved.Lines[0].Type != want[0] || saved.Lines[1].Type != want[1] {
		t.Errorf("unarchived: %d lines, want its two", len(saved.Lines))
	}
	if err := s.Unarchive(b); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Unarchive of a session not archived: %v, want ErrNotFound", err)
	}
	if err := s.Archive(ids.NewV7()); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Archive of no session: %v, want ErrNotFound", err)
	}
}

// archiveHeld: a session a writer holds is not archived: Codex's
// "already has an active writer". Once let go, it is.
func archiveHeld(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	_, th, err := s.Resume(a)
	must(t, "Resume", err)
	if err := s.Archive(a); !errors.Is(err, rollout.ErrLocked) {
		t.Errorf("Archive while it is written: %v, want ErrLocked", err)
	}
	must(t, "Close", th.Close())
	must(t, "Archive", s.Archive(a))
}
