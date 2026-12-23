package threadstore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// plain is a store that is no Searcher: its sessions are searched each
// read back.
type plain struct{ threadstore.Store }

// TestSearchNoSearcher: a store with no Search of its own is searched by
// reading back each session listed: the same hits, the same pages. Its
// archived sessions cannot be read back.
func TestSearchNoSearcher(t *testing.T) {
	l, _ := local(t, true)
	for n := range 5 {
		th, err := l.Create(storetest.Meta(ids.NewV7()))
		if err == nil {
			err = th.Append(storetest.Said("user", "step "+string(rune('a'+n))), storetest.Said("assistant", "done with the step"))
		}
		if err == nil {
			err = th.Persist()
		}
		if err == nil {
			err = th.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var own, each []threadstore.SearchHit
	for _, s := range []threadstore.Store{l, plain{l}} {
		p := threadstore.SearchParams{Term: "step", PageSize: 2}
		for {
			page, err := threadstore.Search(s, p)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := s.(threadstore.Searcher); ok {
				own = append(own, page.Items...)
			} else {
				each = append(each, page.Items...)
			}
			if page.Next == "" {
				break
			}
			p.Cursor = page.Next
		}
	}
	if len(own) != 5 || !slices.Equal(own, each) {
		t.Errorf("own search: %d hits; read back: %d; want the same five", len(own), len(each))
	}
	if _, err := threadstore.Search(plain{l}, threadstore.SearchParams{Term: "step", Archived: true}); !errors.Is(err, threadstore.ErrNoArchivedSearch) {
		t.Errorf("archived, read back: %v, want ErrNoArchivedSearch", err)
	}
}
