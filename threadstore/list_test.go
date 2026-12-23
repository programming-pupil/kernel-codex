package threadstore_test

import (
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// TestListIndexBehind: a session written by a kcodex that keeps no index
// is listed by one that does: its list looks at the files first.
func TestListIndexBehind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	x, _, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	indexed, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: x})
	if err != nil {
		t.Fatal(err)
	}
	old, err := threadstore.NewLocal(dir, threadstore.LocalOptions{}) // no index
	if err != nil {
		t.Fatal(err)
	}
	id := ids.NewV7()
	th, err := old.Create(storetest.Meta(id))
	if err != nil {
		t.Fatal(err)
	}
	if err := th.Append(storetest.Item(1)); err != nil {
		t.Fatal(err)
	}
	if err := th.Persist(); err != nil {
		t.Fatal(err)
	}
	if err := th.Close(); err != nil {
		t.Fatal(err)
	}

	page, err := indexed.List(threadstore.ListParams{})
	if err != nil {
		t.Fatal(err)
	}
	if got := storetest.IDs(page); len(got) != 1 || got[0] != id {
		t.Fatalf("List = %q, want the session the index did not know", got)
	}
	if rows, _ := x.Rows(); len(rows) != 1 {
		t.Errorf("the index has %d rows, want the one List found put in it", len(rows))
	}
}
