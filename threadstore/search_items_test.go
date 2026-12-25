package threadstore_test

import (
	"encoding/json"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/threadstore/storetest"
)

// TestSearchMarkup: a word with <, > or & in it is found, in a session
// written now, with the items a session writes, and in one written before
// Lesson 76, whose file has them as \u003c.
func TestSearchMarkup(t *testing.T) {
	const said = "把 <title> 改成 R&D 周报"
	asBefore, err := json.Marshal(map[string]any{"type": "message", "role": "user",
		"content": []any{map[string]any{"type": "input_text", "text": said}}})
	if err != nil {
		t.Fatal(err)
	}
	l, _ := local(t, true)
	for _, payload := range []any{codexapi.UserMessage(said), json.RawMessage(asBefore)} {
		th, err := l.Create(storetest.Meta(ids.NewV7()))
		if err == nil {
			err = th.Append(rollout.Item{Type: rollout.ResponseItemLine, Payload: payload})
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
	for _, term := range []string{"<title>", "r&d", "改成 R&D"} {
		page, err := threadstore.Search(l, threadstore.SearchParams{Term: term})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 2 {
			t.Errorf("%q: found in %d of the 2 sessions that say it", term, len(page.Items))
		}
	}
}
