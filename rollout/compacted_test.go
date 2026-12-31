package rollout

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 95: the conversation replaced by a shorter one.

// TestReplacedLine: the line as Codex writes it, notes and all, and what is read
// back from it.
func TestReplacedLine(t *testing.T) {
	kept := codexapi.UserMessage("先别提交")
	kept.Notes = []codexapi.Note{{Kind: "user.input", By: codexapi.Author{Type: codexapi.ByUser}}}
	items := []codexapi.Item{kept, codexapi.UserMessage("摘要")}
	it := Replaced("## Task\n改名", items, 2, 0)
	b, err := json.Marshal(it.Payload)
	want := `{"message":"## Task\n改名","replacement_history":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"先别提交"}],"internal_chat_message_metadata_passthrough":` +
		`{"content_item_kinds":["user.input"],"content_item_metadata":[{"provenance":{"type":"user"}}]}},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"摘要"}]}],"window_number":2}`
	if err != nil || it.Type != "compacted" || string(b) != want {
		t.Errorf("%s %s, %v\nwant %s", it.Type, b, err, want)
	}
	c, ok := CompactedIn(Line{Type: it.Type, Payload: b})
	if !ok || c.Message != "## Task\n改名" || c.Window != 2 || !reflect.DeepEqual(c.Items(), items) {
		t.Errorf("read back %+v, %t", c, ok)
	}
	b, err = json.Marshal(Replaced("## Task\n改名", items, 2, 5).Payload)
	if c, ok := CompactedIn(Line{Type: it.Type, Payload: b}); err != nil || !ok || c.Dropped != 5 {
		t.Errorf("read back %+v, %t, %v; want 5 dropped", c, ok, err)
	}
}

// TestCompactedIn: a line that has no whole conversation is none to go on from.
func TestCompactedIn(t *testing.T) {
	for payload, want := range map[string]bool{
		`{"message":"m","replacement_history":[{"type":"message","role":"user"}],"window_number":1}`: true,
		`{"message":"m","replacement_history":[{"type":"message"},{"role":"user"}]}`:                 false, // one is no item
		`{"message":"m","replacement_history":[]}`:                                                   false,
		`{"message":"m"}`:             false, // as Codex wrote it long ago
		`{"replacement_history":"x"}`: false,
		`null`:                        false,
	} {
		if _, ok := CompactedIn(Line{Type: CompactedLine, Payload: json.RawMessage(payload)}); ok != want {
			t.Errorf("%s: %t, want %t", payload, ok, want)
		}
	}
	if _, ok := CompactedIn(Line{Type: ResponseItemLine, Payload: json.RawMessage(`{"replacement_history":[{"type":"message"}]}`)}); ok {
		t.Error("an item of the conversation was taken for a new one")
	}
}

// TestReplacedBySealed: the line of a conversation the server made short: what it made is
// there whole, with nothing for people, and who can read it. Lesson 102.
func TestReplacedBySealed(t *testing.T) {
	items := []codexapi.Item{codexapi.UserMessage("先别提交"), {Type: "compaction", ID: "cmp_1", EncryptedContent: "gAAA"}}
	it := ReplacedBySealed(SealedBy{Model: "gpt-6-luna", CompHash: "3000", Provider: "openai"}, items, 2, 1)
	b, err := json.Marshal(it.Payload)
	want := `{"message":"","replacement_history":[{"type":"message","role":"user","content":[{"type":"input_text","text":"先别提交"}]},` +
		`{"type":"compaction","id":"cmp_1","encrypted_content":"gAAA"}],"window_number":2,"dropped_user_messages":1,"sealed_by":{"model":"gpt-6-luna","comp_hash":"3000","provider":"openai"}}`
	if err != nil || it.Type != CompactedLine || string(b) != want {
		t.Errorf("%s %s, %v\nwant %s", it.Type, b, err, want)
	}
	c, ok := CompactedIn(Line{Type: it.Type, Payload: b})
	if !ok || c.SealedBy == nil || *c.SealedBy != (SealedBy{Model: "gpt-6-luna", CompHash: "3000", Provider: "openai"}) || !reflect.DeepEqual(c.Items(), items) {
		t.Errorf("read back %+v, %t", c, ok)
	}
	if b, err := json.Marshal(ReplacedBySealed(SealedBy{Model: "mine"}, items, 1, 0).Payload); err != nil || !strings.HasSuffix(string(b), `"sealed_by":{"model":"mine"}}`) {
		t.Errorf("of a family nobody knows: %s, %v", b, err)
	}
}
