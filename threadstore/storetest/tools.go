package storetest

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 67: the tests of a session whose host replaced its tools: which
// ones it has when it is read back, forked, rolled back.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{
		{"ToolsResumed", toolsResumed},
		{"ToolsForked", toolsForked},
		{"ToolsRolledBack", toolsRolledBack},
		{"ToolsListedSearched", toolsListedSearched},
	}...)
}

func toolsNamed(names ...string) []dynamic.Tool {
	var ts []dynamic.Tool
	for _, n := range names {
		ts = append(ts, dynamic.Function(n, "What "+n+" is for.", `{"type":"object"}`))
	}
	return ts
}

// wantTools checks the tools of a session read back.
func wantTools(t *testing.T, what string, saved *rollout.Saved, want ...string) {
	t.Helper()
	var got []string
	for _, tool := range saved.HostTools() {
		got = append(got, tool.Name)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%s: the tools are %q, want %q", what, got, want)
	}
}

// replacing is a session of three turns, started with tool first: its host
// had second put in its place before turn 2, and third before turn 3.
func replacing(t *testing.T, s threadstore.Store) string {
	t.Helper()
	meta := Meta(ids.NewV7())
	meta.SetDynamicTools(toolsNamed("first"))
	th, err := s.Create(meta)
	must(t, "Create", err)
	must(t, "Persist", th.Persist())
	Turn(t, th, 1, "task_complete")
	must(t, "Append", th.Append(rollout.ToolsReplaced(meta.ID, toolsNamed("second"))))
	Turn(t, th, 2, "task_complete")
	must(t, "Append", th.Append(rollout.ToolsReplaced(meta.ID, toolsNamed("third"))))
	Turn(t, th, 3, "task_complete")
	must(t, "Close", th.Close())
	return meta.ID
}

// toolsResumed: read back, or resumed, a session has the last tools its
// host gave it, and so again once they are replaced with none.
func toolsResumed(t *testing.T, s threadstore.Store) {
	id := replacing(t, s)
	saved, err := s.Load(id)
	must(t, "Load", err)
	wantTools(t, "read back", saved, "third")
	saved, th, err := s.Resume(id)
	must(t, "Resume", err)
	wantTools(t, "resumed", saved, "third")
	must(t, "Append", th.Append(rollout.ToolsReplaced(id, nil)))
	must(t, "Close", th.Close())
	saved, err = s.Load(id)
	must(t, "Load", err)
	wantTools(t, "taken away", saved)
}

// toolsForked: a fork has the tools its source has now, wherever its
// history ends, whether it copies the lines or points at them; and what
// either host does next is that session's alone.
func toolsForked(t *testing.T, s threadstore.Store) {
	for name, p := range map[string]threadstore.ForkParams{
		"all of it":         {},
		"through turn 1":    {Through: "1"},
		"before turn 3":     {Before: "3"},
		"copied":            {Copy: true},
		"copied, to turn 2": {Copy: true, Through: "2"},
	} {
		id := replacing(t, s)
		p.ID, p.Meta = id, Meta(ids.NewV7())
		saved, th, err := s.Fork(p)
		must(t, "Fork", err)
		wantTools(t, name, saved, "third")
		must(t, "Append", th.Append(rollout.ToolsReplaced(p.Meta.ID, toolsNamed("own"))))
		must(t, "Close", th.Close())
		saved, err = s.Load(p.Meta.ID)
		must(t, "Load", err)
		wantTools(t, name+", then its own", saved, "own")
		saved, err = s.Load(id)
		must(t, "Load", err)
		wantTools(t, name+": the source", saved, "third")

		again := threadstore.ForkParams{ID: p.Meta.ID, Meta: Meta(ids.NewV7())}
		saved, th, err = s.Fork(again)
		must(t, "Fork the fork", err)
		wantTools(t, name+", forked again", saved, "own")
		must(t, "Close", th.Close())
	}
}

// toolsRolledBack: a session rolled back keeps the tools it has: dropping
// the turns since does not undo what its host did. The next replacement
// counts as ever, and the next rollback keeps that.
func toolsRolledBack(t *testing.T, s threadstore.Store) {
	id := replacing(t, s)
	for _, turns := range []int{1, 1} {
		saved, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: turns})
		must(t, "Rollback", err)
		wantTools(t, "rolled back", saved, "third")
		saved, err = s.Load(id)
		must(t, "Load", err)
		wantTools(t, "rolled back, read back", saved, "third")
		for i, l := range saved.Lines {
			if l.Ordinal != uint64(i) {
				t.Fatalf("line %d has ordinal %d", i, l.Ordinal)
			}
		}
	}
	saved, th, err := s.Resume(id)
	must(t, "Resume", err)
	wantTools(t, "resumed", saved, "third")
	must(t, "Append", th.Append(rollout.ToolsReplaced(id, toolsNamed("fourth"))))
	Turn(t, th, 2, "task_complete")
	must(t, "Close", th.Close())
	saved, err = s.Rollback(threadstore.RollbackParams{ID: id, Before: "1"})
	must(t, "Rollback", err)
	wantTools(t, "all its turns dropped", saved, "fourth")
}

// toolsListedSearched: the line is no turn and nothing said: the session is
// listed as before, its turns are counted as before, and a search does not
// find the words of a tool.
func toolsListedSearched(t *testing.T, s threadstore.Store) {
	id := replacing(t, s)
	wantIDs(t, "listed", list(t, s, threadstore.ListParams{}), id)
	if hits := hitIDs(search(t, s, threadstore.SearchParams{Term: "What third is for"})); len(hits) != 0 {
		t.Errorf("a search finds a tool's description: %q", hits)
	}
	saved, err := s.Load(id)
	must(t, "Load", err)
	if n := len(threadstore.TurnStarts(saved.Lines)); n != 3 {
		t.Errorf("%d turns, want 3", n)
	}
}
