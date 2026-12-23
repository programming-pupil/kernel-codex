package storetest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 46: the tests of Rollback. A store may point at the lines kept
// or copy them: the tests read the history back, and do not ask which.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"RollbackDrops", rollbackDrops},
		{"RollbackCountsTurns", rollbackCountsTurns},
		{"RollbackRefused", rollbackRefused},
		{"RollbackLeavesForks", rollbackLeavesForks},
		{"RollbackListedOnce", rollbackListedOnce},
		{"RollbackArchiveDelete", rollbackArchiveDelete},
	}...)
}

// threeTurns is a session kept with three turns ended: its id.
func threeTurns(t *testing.T, s threadstore.Store) string {
	t.Helper()
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	for n := 1; n <= 3; n++ {
		Turn(t, th, n, "task_complete")
	}
	must(t, "Close", th.Close())
	return id
}

// turns are the lines of turns 1, 2, ..., n, ended, as History has them.
func turns(n int) []string {
	var h []string
	for i := 1; i <= n; i++ {
		h = append(h, fmt.Sprint("task_started ", i), fmt.Sprint(i), fmt.Sprint("task_complete ", i))
	}
	return h
}

// loaded is session id's history, read back.
func loaded(t *testing.T, s threadstore.Store, id string) []string {
	t.Helper()
	saved, err := s.Load(id)
	must(t, "Load", err)
	if saved.Meta.ID != id {
		t.Fatalf("Load(%s): the session_meta of %s", id, saved.Meta.ID)
	}
	return History(t, saved)
}

func same(a, b []string) bool { return slices.Equal(a, b) }

// rollbackDrops: the last turns are dropped, by count or before a turn;
// what Rollback returns is what Load reads back after; the session goes
// on from there, its next turn after those kept.
func rollbackDrops(t *testing.T, s threadstore.Store) {
	id := threeTurns(t, s)
	saved, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
	must(t, "Rollback", err)
	if h := History(t, saved); !same(h, turns(2)) {
		t.Errorf("Rollback 1 turn returned %q, want turns 1 and 2", h)
	}
	if h := loaded(t, s, id); !same(h, turns(2)) {
		t.Errorf("read back %q, want turns 1 and 2", h)
	}
	saved, th, err := s.Resume(id)
	must(t, "Resume", err)
	if h := History(t, saved); !same(h, turns(2)) {
		t.Errorf("resumed with %q, want turns 1 and 2", h)
	}
	Turn(t, th, 3, "turn_aborted")
	must(t, "Close", th.Close())
	want := append(turns(2), "task_started 3", "3", "turn_aborted 3")
	if h := loaded(t, s, id); !same(h, want) {
		t.Errorf("gone on: %q, want %q", h, want)
	}
	_, err = s.Rollback(threadstore.RollbackParams{ID: id, Before: "2"})
	must(t, "Rollback before 2", err)
	if h := loaded(t, s, id); !same(h, turns(1)) {
		t.Errorf("before turn 2: %q, want turn 1", h)
	}
	_, err = s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
	must(t, "Rollback the only turn", err)
	if h := loaded(t, s, id); len(h) != 0 {
		t.Errorf("all turns dropped: %q, want nothing", h)
	}
}

// rollbackCountsTurns: a turn is counted once, by its id: one recovered
// has two task_started (Lesson 40), both dropped with it.
func rollbackCountsTurns(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	Turn(t, th, 1, "task_complete")
	must(t, "Append", th.Append(Event("task_started", "2"), Item(2), Event("task_started", "2"), Item(22), Event("task_complete", "2")))
	must(t, "Close", th.Close())
	_, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
	must(t, "Rollback", err)
	if h := loaded(t, s, id); !same(h, turns(1)) {
		t.Errorf("turn 2, started twice, dropped: %q, want turn 1", h)
	}
}

// rollbackRefused: a rollback that names no turns to drop, or a session
// that is not there, or one a writer holds, or one archived, is refused,
// and the session is as it was.
func rollbackRefused(t *testing.T, s threadstore.Store) {
	id := threeTurns(t, s)
	for _, c := range []struct {
		p    threadstore.RollbackParams
		want error
	}{
		{threadstore.RollbackParams{ID: id}, threadstore.ErrRollbackBounds},
		{threadstore.RollbackParams{ID: id, Turns: 1, Before: "2"}, threadstore.ErrRollbackBounds},
		{threadstore.RollbackParams{ID: id, Turns: -1}, threadstore.ErrRollbackBounds},
		{threadstore.RollbackParams{ID: id, Turns: 4}, threadstore.ErrTooFewTurns},
		{threadstore.RollbackParams{ID: id, Before: "9"}, threadstore.ErrNoTurn},
		{threadstore.RollbackParams{ID: ids.NewV7(), Turns: 1}, threadstore.ErrNotFound},
	} {
		if _, err := s.Rollback(c.p); !errors.Is(err, c.want) {
			t.Errorf("Rollback(%+v) = %v, want %v", c.p, err, c.want)
		}
	}
	_, th, err := s.Resume(id)
	must(t, "Resume", err)
	if _, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); !errors.Is(err, rollout.ErrLocked) {
		t.Errorf("Rollback with a writer: %v, want rollout.ErrLocked", err)
	}
	must(t, "Close", th.Close())
	must(t, "Archive", s.Archive(id))
	if _, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1}); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Rollback of an archived session: %v, want ErrNotFound", err)
	}
	must(t, "Unarchive", s.Unarchive(id))
	if h := loaded(t, s, id); !same(h, turns(3)) {
		t.Errorf("after the refusals: %q, want all three turns", h)
	}
}

// rollbackLeavesForks: a fork of a session keeps all it took when the
// session is rolled back, copied or pointing; and a fork rolled back past
// where it was forked leaves its source as it is.
func rollbackLeavesForks(t *testing.T, s threadstore.Store) {
	src := threeTurns(t, s)
	var forks []string
	for _, cp := range []bool{false, true} {
		id := ids.NewV7()
		_, th, err := s.Fork(threadstore.ForkParams{ID: src, Meta: Meta(id), Through: "2", Copy: cp})
		must(t, "Fork", err)
		Turn(t, th, 3, "task_complete")
		must(t, "Close", th.Close())
		forks = append(forks, id)
	}
	_, err := s.Rollback(threadstore.RollbackParams{ID: src, Turns: 3})
	must(t, "Rollback the source", err)
	for _, id := range forks {
		if h := loaded(t, s, id); !same(h, turns(3)) {
			t.Errorf("fork %s, its source rolled back: %q, want all it took and its own turn", id, h)
		}
	}
	_, err = s.Rollback(threadstore.RollbackParams{ID: forks[0], Turns: 2})
	must(t, "Rollback the fork", err)
	if h := loaded(t, s, forks[0]); !same(h, turns(1)) {
		t.Errorf("fork rolled back past where it was forked: %q, want turn 1", h)
	}
	if h := loaded(t, s, src); len(h) != 0 {
		t.Errorf("the source: %q, want what it was rolled back to, nothing", h)
	}
}

// rollbackListedOnce: a session rolled back is listed once, as it was
// named, its title its first message; what was said in a turn dropped is
// found no more, what was said before it still is.
func rollbackListedOnce(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	must(t, "Append", th.Append(Event("task_started", "1"), Said("user", "fix the login page"), Event("task_complete", "1")))
	must(t, "Append", th.Append(Event("task_started", "2"), Said("user", "now the signup page"), Event("task_complete", "2")))
	must(t, "Close", th.Close())
	must(t, "SetName", s.SetName(id, "auth pages"))
	_, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
	must(t, "Rollback", err)
	page := list(t, s, threadstore.ListParams{})
	if len(page.Items) != 1 || page.Items[0].ID != id || page.Items[0].Title() != "auth pages" || page.Items[0].Preview != "fix the login page" {
		t.Errorf("listed %+v, want the session once, named, its first message its preview", page.Items)
	}
	if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: "signup"})); len(ids) != 0 {
		t.Errorf("signup: %q, want none: said in the turn dropped", ids)
	}
	if ids := hitIDs(search(t, s, threadstore.SearchParams{Term: "login"})); len(ids) != 1 || ids[0] != id {
		t.Errorf("login: %q, want the session: said in the turn kept", ids)
	}
}

// rollbackArchiveDelete: a session rolled back is archived, unarchived
// and deleted whole: listed among the archived once, back with what it
// was rolled back to, then gone.
func rollbackArchiveDelete(t *testing.T, s threadstore.Store) {
	id := threeTurns(t, s)
	_, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
	must(t, "Rollback", err)
	must(t, "Archive", s.Archive(id))
	if page := list(t, s, threadstore.ListParams{}); len(page.Items) != 0 {
		t.Errorf("archived, listed still: %+v", page.Items)
	}
	if page, err := s.List(threadstore.ListParams{Archived: true}); err == nil && (len(page.Items) != 1 || page.Items[0].ID != id) {
		t.Errorf("archived: %+v, want the session once", page.Items)
	}
	must(t, "Unarchive", s.Unarchive(id))
	if h := loaded(t, s, id); !same(h, turns(2)) {
		t.Errorf("unarchived: %q, want turns 1 and 2", h)
	}
	must(t, "Delete", s.Delete(id))
	if _, err := s.Load(id); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Load after Delete: %v, want ErrNotFound", err)
	}
	for _, archived := range []bool{false, true} {
		if page, err := s.List(threadstore.ListParams{Archived: archived}); err == nil && len(page.Items) != 0 {
			t.Errorf("deleted, listed still (archived %v): %+v", archived, page.Items)
		}
	}
	if err := s.Delete(id); !errors.Is(err, threadstore.ErrNotFound) || strings.Contains(err.Error(), "references") {
		t.Errorf("Delete again: %v, want ErrNotFound", err)
	}
}
