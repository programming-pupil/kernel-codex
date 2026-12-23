package storetest

import (
	"errors"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 44: the tests of Delete.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"DeleteGone", deleteGone},
		{"DeleteHeld", deleteHeld},
	}...)
}

// deleteGone: a session deleted, archived or not, is gone: not listed,
// not resumed nor read back, not deleted again. The others stay.
func deleteGone(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	b := session(t, s, Meta(ids.NewV7()), 2)
	c := session(t, s, Meta(ids.NewV7()), 3)
	must(t, "SetName", s.SetName(a, "gone soon"))
	must(t, "Delete", s.Delete(a))
	must(t, "Archive", s.Archive(c))
	must(t, "Delete archived", s.Delete(c))
	wantIDs(t, "listed", list(t, s, threadstore.ListParams{}), b)
	wantIDs(t, "archived", list(t, s, threadstore.ListParams{Archived: true}))
	wantIDs(t, "by its name", list(t, s, threadstore.ListParams{Name: "gone soon"}))
	for what, err := range map[string]error{
		"Resume": func() error { _, _, err := s.Resume(a); return err }(),
		"Load":   func() error { _, err := s.Load(a); return err }(),
		"Delete": s.Delete(a),
	} {
		if !errors.Is(err, threadstore.ErrNotFound) {
			t.Errorf("%s of a session deleted: %v, want ErrNotFound", what, err)
		}
	}
	if _, err := s.Load(b); err != nil {
		t.Errorf("Load of the session kept: %v", err)
	}
}

// deleteHeld: a session a writer holds is not deleted; once let go, it is.
func deleteHeld(t *testing.T, s threadstore.Store) {
	a := session(t, s, Meta(ids.NewV7()), 1)
	_, th, err := s.Resume(a)
	must(t, "Resume", err)
	if err := s.Delete(a); !errors.Is(err, rollout.ErrLocked) {
		t.Errorf("Delete while it is written: %v, want ErrLocked", err)
	}
	must(t, "Close", th.Close())
	must(t, "Delete", s.Delete(a))
}
