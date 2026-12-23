package storetest

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 45: the tests of Fork. A store may copy the history or point at
// it: the tests read it back, and do not ask which.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"ForkTakes", forkTakes},
		{"ForkRefused", forkRefused},
		{"ForkApart", forkApart},
		{"ForkNamed", forkNamed},
	}...)
}

// History is what lines say, in order, but for the session_meta lines: a
// fork that copies the history has the source's after its own, one that
// points at it has it before. An Item is its text, an Event its type and
// turn: "task_started 1". It checks that the lines are numbered 0, 1, 2,
// ..., each once.
func History(t *testing.T, saved *rollout.Saved) []string {
	t.Helper()
	var h []string
	for i, l := range saved.Lines {
		if l.Ordinal != uint64(i) {
			t.Fatalf("line %d has ordinal %d: a history is numbered from 0, one by one", i, l.Ordinal)
		}
		switch l.Type {
		case rollout.SessionMetaLine:
		case rollout.EventMsgLine:
			var ev struct {
				Type string `json:"type"`
				Turn string `json:"turn_id"`
			}
			if json.Unmarshal(l.Payload, &ev) != nil {
				t.Fatalf("line %d: %s", i, l.Payload)
			}
			h = append(h, ev.Type+" "+ev.Turn)
		default:
			h = append(h, text(t, l))
		}
	}
	return h
}

// twoTurns is a session kept with two turns ended: its id.
func twoTurns(t *testing.T, s threadstore.Store) string {
	t.Helper()
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	Turn(t, th, 1, "task_complete")
	Turn(t, th, 2, "turn_aborted")
	must(t, "Close", th.Close())
	return id
}

var (
	turn1 = []string{"task_started 1", "1", "task_complete 1"}
	turn2 = []string{"task_started 2", "2", "turn_aborted 2"}
)

// forkTakes: a fork starts with the source's history, all of it, through
// a turn, or before one; as kept at once, and read back with the new
// session's id, from where it was forked.
func forkTakes(t *testing.T, s threadstore.Store) {
	src := twoTurns(t, s)
	for _, c := range []struct {
		name            string
		through, before string
		want            []string
	}{
		{"all", "", "", slices.Concat(turn1, turn2)},
		{"through 1", "1", "", turn1},
		{"through 2", "2", "", slices.Concat(turn1, turn2)},
		{"before 2", "", "2", turn1},
		{"before 1", "", "1", nil},
	} {
		for _, cp := range []bool{false, true} {
			id := ids.NewV7()
			saved, th, err := s.Fork(threadstore.ForkParams{ID: src, Meta: Meta(id), Through: c.through, Before: c.before, Copy: cp})
			must(t, "Fork "+c.name, err)
			if saved.Meta.ID != id || saved.Meta.ForkedFromID != src {
				t.Errorf("%s: read back as session %q forked from %q, want %q from %q", c.name, saved.Meta.ID, saved.Meta.ForkedFromID, id, src)
			}
			if got := History(t, saved); !slices.Equal(got, c.want) {
				t.Errorf("%s (copy %v): the fork starts with %q, want %q", c.name, cp, got, c.want)
			}
			// Kept at once: read back with no Persist, and its writer open.
			loaded, err := s.Load(id)
			must(t, "Load of the fork", err)
			if got := History(t, loaded); !slices.Equal(got, c.want) {
				t.Errorf("%s (copy %v): Load reads %q, want %q", c.name, cp, got, c.want)
			}
			must(t, "Close", th.Close())
		}
	}
}

// forkRefused: a fork of no session, of an archived one, through a turn
// still running, of a turn there is not, through one and before another.
func forkRefused(t *testing.T, s threadstore.Store) {
	src, th := create(t, s)
	must(t, "Persist", th.Persist())
	Turn(t, th, 1, "task_complete")
	Turn(t, th, 2, "") // still running
	defer th.Close()
	archived := twoTurns(t, s)
	must(t, "Archive", s.Archive(archived))
	for _, c := range []struct {
		name string
		p    threadstore.ForkParams
		want error
	}{
		{"of no session", threadstore.ForkParams{ID: ids.NewV7()}, threadstore.ErrNotFound},
		{"of an archived session", threadstore.ForkParams{ID: archived}, threadstore.ErrNotFound},
		{"through a turn running", threadstore.ForkParams{ID: src, Through: "2"}, threadstore.ErrTurnInProgress},
		{"through no turn", threadstore.ForkParams{ID: src, Through: "9"}, threadstore.ErrNoTurn},
		{"before no turn", threadstore.ForkParams{ID: src, Before: "9"}, threadstore.ErrNoTurn},
		{"through and before", threadstore.ForkParams{ID: src, Through: "1", Before: "2"}, threadstore.ErrBothBounds},
	} {
		c.p.Meta = Meta(ids.NewV7())
		if _, fth, err := s.Fork(c.p); !errors.Is(err, c.want) {
			t.Errorf("fork %s: %v, want %v", c.name, err, c.want)
			if fth != nil {
				fth.Close()
			}
		}
		if _, err := s.Load(c.p.Meta.ID); !errors.Is(err, threadstore.ErrNotFound) {
			t.Errorf("fork %s left a session behind: %v", c.name, err)
		}
	}
	// A turn still running is taken all the same, with all of it: the
	// session forked, not the store, says it was stopped.
	_, fth, err := s.Fork(threadstore.ForkParams{ID: src, Meta: Meta(ids.NewV7())})
	must(t, "Fork with a turn running", err)
	must(t, "Close", fth.Close())
}

// forkApart: the source and the fork each write on, its writer open as
// the fork is made: each reads back its own, the fork the source's
// history up to where it was forked, then its own, numbered on; and so
// once resumed, and a page at a time.
func forkApart(t *testing.T, s threadstore.Store) {
	src, th := create(t, s)
	must(t, "Persist", th.Persist())
	Turn(t, th, 1, "task_complete")
	id := ids.NewV7()
	_, fth, err := s.Fork(threadstore.ForkParams{ID: src, Meta: Meta(id)})
	must(t, "Fork", err)
	Turn(t, th, 2, "task_complete")
	Turn(t, fth, 3, "task_complete")
	must(t, "Close", th.Close())
	must(t, "Close", fth.Close())

	turn := func(n string) []string { return []string{"task_started " + n, n, "task_complete " + n} }
	for who, c := range map[string]struct {
		id   string
		want []string
	}{
		"the source": {src, slices.Concat(turn("1"), turn("2"))},
		"the fork":   {id, slices.Concat(turn("1"), turn("3"))},
	} {
		saved, err := s.Load(c.id)
		must(t, "Load", err)
		if got := History(t, saved); !slices.Equal(got, c.want) {
			t.Errorf("%s reads back %q, want %q", who, got, c.want)
		}
	}

	saved, rth, err := s.Resume(id)
	must(t, "Resume the fork", err)
	if got, want := History(t, saved), slices.Concat(turn("1"), turn("3")); !slices.Equal(got, want) {
		t.Errorf("the fork resumed reads back %q, want %q", got, want)
	}
	Turn(t, rth, 4, "task_complete")
	must(t, "Close", rth.Close())
	saved, err = s.Load(id)
	must(t, "Load", err)
	if got, want := History(t, saved), slices.Concat(turn("1"), turn("3"), turn("4")); !slices.Equal(got, want) {
		t.Errorf("the fork resumed and written on reads back %q, want %q", got, want)
	}

	var got []string
	p := threadstore.TurnsParams{Limit: 2}
	for range 5 {
		page, err := threadstore.Turns(s, id, p)
		must(t, "Turns", err)
		for _, tu := range page.Turns {
			got = append(got, tu.ID)
		}
		if p.Cursor = page.Next; p.Cursor == "" {
			break
		}
	}
	if want := []string{"4", "3", "1"}; !slices.Equal(got, want) {
		t.Errorf("the fork's turns, newest first: %q, want %q", got, want)
	}
}

// forkNamed: a fork is named as its source is, and listed beside it,
// titled by the source's first message from the user, even before one
// of its own.
func forkNamed(t *testing.T, s threadstore.Store) {
	src := twoTurns(t, s)
	must(t, "SetName", s.SetName(src, "the plan"))
	for _, cp := range []bool{false, true} {
		id := ids.NewV7()
		_, th, err := s.Fork(threadstore.ForkParams{ID: src, Meta: Meta(id), Copy: cp})
		must(t, "Fork", err)
		must(t, "Close", th.Close())
		page, err := s.List(threadstore.ListParams{Name: "the plan"})
		must(t, "List", err)
		var fork *threadstore.ThreadInfo
		for i, info := range page.Items {
			if info.ID == id {
				fork = &page.Items[i]
			}
		}
		if fork == nil {
			t.Fatalf("copy %v: the fork is not listed by its source's name", cp)
		}
		if fork.Preview != "1" {
			t.Errorf("copy %v: the fork's preview is %q, want the source's first message %q", cp, fork.Preview, "1")
		}
	}
}
