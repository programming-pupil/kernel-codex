// Package storetest checks that a threadstore.Store keeps sessions as a
// store must: the same tests, whatever is behind it. Run them on a store
// of your own:
//
//	func TestMyStore(t *testing.T) {
//		storetest.Run(t, func(t *testing.T) threadstore.Store { return newMyStore(t) })
//	}
//
// as Go's testing/fstest checks an fs.FS (TestFS), and x/net's nettest a
// net.Conn. Lesson 43. Codex checks its stores apart, each with tests of
// its own; one of app-server's runs a turn on its in-memory store, and
// checks that nothing was written to the local one meanwhile
// (app-server/tests/suite/v2/remote_thread_store.rs).
package storetest

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Run runs the tests of a Store, each a subtest, each on a store of its
// own: open makes one, empty. Each test says, if it fails, what a store
// does wrong.
func Run(t *testing.T, open func(t *testing.T) threadstore.Store) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, open(t)) })
	}
}

var cases = []struct {
	name string
	run  func(*testing.T, threadstore.Store)
}{
	{"NothingKeptBeforePersist", nothingKeptBeforePersist},
	{"PersistKeepsInOrder", persistKeepsInOrder},
	{"LoadSeesEachAppend", loadSeesEachAppend},
	{"ResumeWritesOn", resumeWritesOn},
	{"OneWriter", oneWriter},
	{"NotFound", notFound},
	{"ClosedThread", closedThread},
	{"SessionsApart", sessionsApart},
	{"TurnPages", turnPages},
}

// Meta is the first line of a session the tests make: id, a new one.
func Meta(id string) rollout.SessionMeta {
	return rollout.SessionMeta{ID: id, Cwd: "/work", Originator: "kcodex", CLIVersion: "0.43.0",
		Source: "exec", ModelProvider: "openai"}
}

// Item is a line the tests write: a message of the conversation, its
// text n.
func Item(n int) rollout.Item {
	return rollout.Item{Type: rollout.ResponseItemLine, Payload: map[string]any{
		"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": fmt.Sprint(n)}},
	}}
}

// Texts are the texts of the messages in lines (Item), in order, after
// checking that the first line is session id's session_meta and that the
// lines are numbered 0, 1, 2, ...
func Texts(t *testing.T, saved *rollout.Saved, id string) []string {
	t.Helper()
	if saved.Meta.ID != id {
		t.Fatalf("read back: session %q, want %q", saved.Meta.ID, id)
	}
	var texts []string
	for i, l := range saved.Lines {
		if l.Ordinal != uint64(i) {
			t.Fatalf("line %d has ordinal %d: lines are numbered from 0, one by one", i, l.Ordinal)
		}
		if i == 0 {
			if l.Type != rollout.SessionMetaLine {
				t.Fatalf("first line is %q, want %q", l.Type, rollout.SessionMetaLine)
			}
			continue
		}
		texts = append(texts, text(t, l))
	}
	return texts
}

func text(t *testing.T, l rollout.Line) string {
	t.Helper()
	var p struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if l.Type != rollout.ResponseItemLine || json.Unmarshal(l.Payload, &p) != nil || len(p.Content) != 1 {
		t.Fatalf("line %d is not one Item wrote: %s %s", l.Ordinal, l.Type, l.Payload)
	}
	return p.Content[0].Text
}

func nums(ns ...int) []string {
	var s []string
	for _, n := range ns {
		s = append(s, fmt.Sprint(n))
	}
	return s
}

func create(t *testing.T, s threadstore.Store) (string, threadstore.Thread) {
	t.Helper()
	id := ids.NewV7()
	th, err := s.Create(Meta(id))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return id, th
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// nothingKeptBeforePersist: what a session appends waits in its Thread
// until Persist; a session closed before it leaves nothing.
func nothingKeptBeforePersist(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Append", th.Append(Item(1)))
	if _, err := s.Load(id); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Load before Persist: %v, want ErrNotFound: nothing is kept yet", err)
	}
	must(t, "Close", th.Close())
	if _, err := s.Load(id); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Load of a session closed before Persist: %v, want ErrNotFound: it leaves nothing", err)
	}
}

// persistKeepsInOrder: Persist keeps the first line and all that waited,
// in order; what comes after, in order after it.
func persistKeepsInOrder(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Append", th.Append(Item(1), Item(2)))
	must(t, "Persist", th.Persist())
	must(t, "Append", th.Append(Item(3)))
	must(t, "Close", th.Close())
	saved, err := s.Load(id)
	must(t, "Load", err)
	if got := Texts(t, saved, id); !slices.Equal(got, nums(1, 2, 3)) {
		t.Errorf("read back %q, want %q", got, nums(1, 2, 3))
	}
}

// loadSeesEachAppend: once persisted, each Append is kept before it
// returns: Load sees it, while the writer is still open.
func loadSeesEachAppend(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	defer th.Close()
	must(t, "Persist", th.Persist())
	var want []string
	for n := 1; n <= 3; n++ {
		must(t, "Append", th.Append(Item(n)))
		want = append(want, fmt.Sprint(n))
		saved, err := s.Load(id)
		must(t, "Load", err)
		if got := Texts(t, saved, id); !slices.Equal(got, want) {
			t.Fatalf("after Append %d, Load reads %q, want %q", n, got, want)
		}
	}
}

// resumeWritesOn: a session closed and resumed reads back what it kept,
// and writes on after it, numbered on.
func resumeWritesOn(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Append", th.Append(Item(1)))
	must(t, "Persist", th.Persist())
	must(t, "Close", th.Close())

	saved, th2, err := s.Resume(id)
	must(t, "Resume", err)
	if got := Texts(t, saved, id); !slices.Equal(got, nums(1)) {
		t.Errorf("Resume read back %q, want %q", got, nums(1))
	}
	must(t, "Append after Resume", th2.Append(Item(2)))
	must(t, "Close", th2.Close())
	saved, err = s.Load(id)
	must(t, "Load", err)
	if got := Texts(t, saved, id); !slices.Equal(got, nums(1, 2)) {
		t.Errorf("after Resume and Append, read back %q, want %q", got, nums(1, 2))
	}
}

// oneWriter: a session has one writer at a time: Resume of a session
// whose writer is open is refused with rollout.ErrLocked, and works once
// it is closed.
func oneWriter(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	if _, _, err := s.Resume(id); !errors.Is(err, rollout.ErrLocked) {
		t.Fatalf("Resume while its writer is open: %v, want rollout.ErrLocked", err)
	}
	must(t, "Close", th.Close())
	_, th2, err := s.Resume(id)
	must(t, "Resume once closed", err)
	if _, _, err := s.Resume(id); !errors.Is(err, rollout.ErrLocked) {
		t.Errorf("Resume while a resumed writer is open: %v, want rollout.ErrLocked", err)
	}
	must(t, "Close", th2.Close())
	if _, th3, err := s.Resume(id); err != nil {
		t.Errorf("Resume once the resumed writer closed: %v", err)
	} else {
		must(t, "Close", th3.Close())
	}
}

// notFound: a session the store never kept.
func notFound(t *testing.T, s threadstore.Store) {
	id := ids.NewV7()
	if _, err := s.Load(id); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Load of a session never kept: %v, want ErrNotFound", err)
	}
	if _, _, err := s.Resume(id); !errors.Is(err, threadstore.ErrNotFound) {
		t.Errorf("Resume of a session never kept: %v, want ErrNotFound", err)
	}
}

// closedThread: a closed Thread takes nothing more, and keeps nothing of
// what it is given.
func closedThread(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	must(t, "Close", th.Close())
	if err := th.Append(Item(1)); !errors.Is(err, rollout.ErrClosed) {
		t.Errorf("Append after Close: %v, want rollout.ErrClosed", err)
	}
	if err := th.Close(); err != nil {
		t.Errorf("Close again: %v, want nil", err)
	}
	saved, err := s.Load(id)
	must(t, "Load", err)
	if got := Texts(t, saved, id); len(got) != 0 {
		t.Errorf("read back %q: a closed Thread kept them", got)
	}
}

// sessionsApart: two sessions written at once keep each its own lines.
func sessionsApart(t *testing.T, s threadstore.Store) {
	id1, th1 := create(t, s)
	id2, th2 := create(t, s)
	must(t, "Persist", th1.Persist())
	must(t, "Persist", th2.Persist())
	must(t, "Append", th1.Append(Item(1)))
	must(t, "Append", th2.Append(Item(2)))
	must(t, "Append", th1.Append(Item(3)))
	must(t, "Close", th1.Close())
	must(t, "Close", th2.Close())
	for id, want := range map[string][]string{id1: nums(1, 3), id2: nums(2)} {
		saved, err := s.Load(id)
		must(t, "Load", err)
		if got := Texts(t, saved, id); !slices.Equal(got, want) {
			t.Errorf("session %s read back %q, want %q", id, got, want)
		}
	}
}

// Event is an event line of turn: task_started, task_complete,
// turn_aborted, as a session writes them.
func Event(typ, turn string) rollout.Item {
	return rollout.Item{Type: rollout.EventMsgLine, Payload: map[string]any{"type": typ, "turn_id": turn}}
}

// Turn appends a turn to th: its task_started, its item n, and how it
// ends: end is the type of its last event, or "" for none yet.
func Turn(t *testing.T, th threadstore.Thread, n int, end string) {
	t.Helper()
	items := []rollout.Item{Event("task_started", fmt.Sprint(n)), Item(n)}
	if end != "" {
		items = append(items, Event(end, fmt.Sprint(n)))
	}
	must(t, "Append", th.Append(items...))
}

// turnPages: a session's turns, a page at a time (threadstore.Turns),
// newest first and the other way, the cursor of each page leading to the
// next; a cursor of another session, or the other way, is refused.
func turnPages(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	Turn(t, th, 1, "task_complete")
	Turn(t, th, 2, "task_complete")
	Turn(t, th, 3, "turn_aborted")
	Turn(t, th, 4, "task_complete")
	Turn(t, th, 5, "") // still running
	must(t, "Close", th.Close())

	for _, asc := range []bool{false, true} {
		want := [][]string{{"5", "4"}, {"3", "2"}, {"1"}}
		if asc {
			want = [][]string{{"1", "2"}, {"3", "4"}, {"5"}}
		}
		var got [][]string
		p := threadstore.TurnsParams{Limit: 2, Asc: asc}
		for range 10 {
			page, err := threadstore.Turns(s, id, p)
			must(t, "Turns", err)
			var ids []string
			for _, tu := range page.Turns {
				ids = append(ids, tu.ID)
				if len(tu.Lines) == 0 || tu.Lines[0].Type != rollout.EventMsgLine {
					t.Fatalf("turn %s does not start with its task_started: %v", tu.ID, tu.Lines)
				}
				if got := text(t, tu.Lines[1]); got != tu.ID {
					t.Errorf("turn %s has item %q", tu.ID, got)
				}
				wantStatus := map[string]string{"3": "interrupted", "5": "in_progress"}[tu.ID]
				if wantStatus == "" {
					wantStatus = "completed"
				}
				if tu.Status != wantStatus {
					t.Errorf("turn %s is %q, want %q", tu.ID, tu.Status, wantStatus)
				}
			}
			got = append(got, ids)
			if page.Next == "" {
				break
			}
			p.Cursor = page.Next
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("asc %v: pages %q, want %q", asc, got, want)
		}
	}

	first, err := threadstore.Turns(s, id, threadstore.TurnsParams{Limit: 2})
	must(t, "Turns", err)
	other, th2 := create(t, s)
	must(t, "Persist", th2.Persist())
	Turn(t, th2, 1, "task_complete")
	must(t, "Close", th2.Close())
	for what, p := range map[string]struct {
		id string
		p  threadstore.TurnsParams
	}{
		"not a cursor":      {id, threadstore.TurnsParams{Cursor: "no-such-cursor"}},
		"the other way":     {id, threadstore.TurnsParams{Cursor: first.Next, Asc: true}},
		"another session's": {other, threadstore.TurnsParams{Cursor: first.Next}},
	} {
		if _, err := threadstore.Turns(s, p.id, p.p); !errors.Is(err, threadstore.ErrInvalidCursor) {
			t.Errorf("a cursor that is %s: %v, want ErrInvalidCursor", what, err)
		}
	}
}
