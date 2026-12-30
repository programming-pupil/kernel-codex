package storetest

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 89: what a session cost, and what a rollback and a fork make of it.

func init() {
	cases = append(cases, struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{"SpentStays", spentStays})
}

// spent is how many requests session id is in the account for, and the
// input of all: read back as a session would.
func spent(t *testing.T, s threadstore.Store, id string) (requests int, input int64) {
	t.Helper()
	saved, err := s.Load(id)
	must(t, "Load", err)
	a := spend.Sum(spend.In(id, saved.Lines))
	return a.Requests(), a.Sum().Input
}

// spentStays: a turn dropped was paid for, and dropped again, once: the
// account is what it was. A fork starts with none, whatever its history has.
func spentStays(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	request := func(id string, input int64) {
		t.Helper()
		must(t, "Append", th.Append(spend.Line(id, spend.Entry{For: spend.Turn, Counts: &spend.Counts{Input: input}})))
	}
	for n := 1; n <= 3; n++ {
		request(id, 1<<n)
		Turn(t, th, n, "task_complete")
	}
	must(t, "Close", th.Close())
	want := func(when, id string, n int, in int64) {
		t.Helper()
		if gotN, got := spent(t, s, id); gotN != n || got != in {
			t.Errorf("%s: %d requests, %d tokens; want %d, %d", when, gotN, got, n, in)
		}
	}
	want("as it was", id, 3, 14)
	for i, p := range []threadstore.RollbackParams{{Turns: 1}, {Turns: 1}, {Before: "1"}} {
		p.ID = id
		_, err := s.Rollback(p)
		must(t, "Rollback", err)
		want("rolled back "+string(rune('1'+i)), id, 3, 14)
	}
	_, th, err := s.Resume(id)
	must(t, "Resume", err)
	request(id, 100)
	Turn(t, th, 1, "task_complete")
	must(t, "Close", th.Close())
	want("gone on", id, 4, 114)

	meta := Meta("019b4a2e-0000-7000-8000-000000000089")
	_, th, err = s.Fork(threadstore.ForkParams{ID: id, Meta: meta})
	must(t, "Fork", err)
	want("a fork", meta.ID, 0, 0)
	request(meta.ID, 1000)
	Turn(t, th, 2, "task_complete")
	must(t, "Close", th.Close())
	want("the fork, gone on", meta.ID, 1, 1000)
	want("the other, still", id, 4, 114)
}
