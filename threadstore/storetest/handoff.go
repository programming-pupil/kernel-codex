package storetest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 109: which files a session has changed.

func init() {
	cases = append(cases, struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{"FilesStayChanged", filesStayChanged})
}

// filesStayChanged: a turn is dropped, by a rollback or since a fork is from before it, and the
// files it has changed are as it left them: the session says so still.
func filesStayChanged(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	changes := func(files ...rollout.ChangedFile) {
		t.Helper()
		must(t, "Append", th.Append(rollout.Item{Type: rollout.EventMsgLine, Payload: rollout.FilesChanged{Type: "files_changed", TurnID: "1", Files: files}}))
	}
	Turn(t, th, 1, "task_complete")
	changes(rollout.ChangedFile{Status: "M", Path: "/w/a"})
	Turn(t, th, 2, "task_complete")
	changes(rollout.ChangedFile{Status: "M", Path: "/w/a"}, rollout.ChangedFile{Status: "A", Path: "/w/b"})
	Turn(t, th, 3, "task_complete")
	changes(rollout.ChangedFile{Status: "M", Path: "/w/b"}, rollout.ChangedFile{Status: "D", Path: "/w/c"})
	must(t, "Close", th.Close())
	want := func(when, id, want string) {
		t.Helper()
		saved, err := s.Load(id)
		must(t, "Load", err)
		files, untold := rollout.Changed(saved.Lines)
		var got []string
		for _, f := range files {
			say := f.Path + " " + f.How
			if f.Dropped {
				say += " dropped"
			}
			got = append(got, say)
		}
		if s := strings.Join(got, ", "); s != want || untold {
			t.Errorf("%s: %s, %v; want %s", when, s, untold, want)
		}
	}
	want("as it was", id, "/w/a changed, /w/b added, /w/c deleted")
	for _, cp := range []bool{false, true} {
		for before, says := range map[string]string{"": "/w/a changed, /w/b added, /w/c deleted", "3": "/w/a changed, /w/b added, /w/c deleted dropped",
			"2": "/w/a changed, /w/b added dropped, /w/c deleted dropped", "1": "/w/a changed dropped, /w/b added dropped, /w/c deleted dropped"} {
			saved, th, err := s.Fork(threadstore.ForkParams{ID: id, Meta: Meta(ids.NewV7()), Before: before, Copy: cp})
			must(t, "Fork", err)
			must(t, "Close", th.Close())
			want(fmt.Sprintf("forked before %q, copy %v", before, cp), saved.Meta.ID, says)
		}
	}
	for i, says := range []string{"/w/a changed, /w/b added, /w/c deleted dropped", "/w/a changed, /w/b added dropped, /w/c deleted dropped"} {
		_, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
		must(t, "Rollback", err)
		want(fmt.Sprintf("rolled back %d", i+1), id, says)
	}
	_, th, err := s.Resume(id)
	must(t, "Resume", err)
	Turn(t, th, 2, "task_complete")
	changes(rollout.ChangedFile{Status: "D", Path: "/w/b"}, rollout.ChangedFile{Status: "A", Path: "/w/c"})
	must(t, "Close", th.Close())
	want("gone on", id, "/w/a changed, /w/c changed")
}
