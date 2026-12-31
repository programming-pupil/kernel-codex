package codexapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 102: what the server makes of a conversation.

// TestSealedItem: a reply of OpenAI's, but for what is sealed, which is cut short here;
// read, and written as it has to go back; in a session's file too.
func TestSealedItem(t *testing.T) {
	const from = `{"encrypted_content":"gAAAAABrNhOt…i-vrkw==","id":"cmp_1","type":"compaction"}`
	for _, tt := range []struct{ name, in, want string }{
		{"as it comes", from, `{"type":"compaction","id":"cmp_1","encrypted_content":"gAAAAABrNhOt…i-vrkw=="}`},
		{"by its earlier name", strings.Replace(from, `"compaction"`, `"compaction_summary"`, 1), `{"type":"compaction","id":"cmp_1","encrypted_content":"gAAAAABrNhOt…i-vrkw=="}`},
		{"the other kind", `{"type":"context_compaction","encrypted_content":"gA"}`, `{"type":"context_compaction","encrypted_content":"gA"}`},
	} {
		var it codexapi.Item
		if err := json.Unmarshal([]byte(tt.in), &it); err != nil {
			t.Fatal(err)
		}
		if !it.IsSealed() || it.FromModel() || it.IsToolCall() || it.IsToolOutput() {
			t.Errorf("%s: %+v is not what it should be", tt.name, it)
		}
		if b, err := json.Marshal(it); err != nil || string(b) != tt.want {
			t.Errorf("%s: goes back as %s, %v", tt.name, b, err)
		}
		if b, err := json.Marshal(codexapi.Filed(it)); err != nil || string(b) != tt.want {
			t.Errorf("%s: filed as %s, %v", tt.name, b, err)
		}
	}
	trigger := codexapi.CompactionTrigger()
	if b, _ := json.Marshal(trigger); string(b) != `{"type":"compaction_trigger"}` || trigger.IsSealed() {
		t.Errorf("the trigger is %s", b)
	}
}
