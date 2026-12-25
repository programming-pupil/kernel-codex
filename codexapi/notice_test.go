package codexapi

import (
	"encoding/json"
	"testing"
)

// TestScriptNotice: what a script says is one more output of its call, of
// the call's own kind, and says which script it was; and is read back.
func TestScriptNotice(t *testing.T) {
	for _, tc := range []struct{ kind, want string }{
		{"custom_tool_call", `{"type":"custom_tool_call_output","call_id":"a","output":"Notice from the script with cell ID 12. ` + noticeRule + `\nfound: 1\n2"}`},
		{"function_call", `{"type":"function_call_output","call_id":"a","output":"Notice from the script with cell ID 12. ` + noticeRule + `\nfound: 1\n2"}`},
	} {
		it := ScriptNotice(Item{Type: tc.kind, CallID: "a", Name: "exec"}, 12, "found: 1\n2")
		if b, err := json.Marshal(it); err != nil || string(b) != tc.want {
			t.Errorf("%s, %v; want %s", b, err, tc.want)
		}
		if cell, text, ok := it.Notice(); cell != 12 || text != "found: 1\n2" || !ok {
			t.Errorf("read back: %d, %q, %v", cell, text, ok)
		}
	}
	call := Item{Type: "function_call", CallID: "a"}
	for _, it := range []Item{
		UserMessage("Notice from the script with cell ID 1. " + noticeRule + "\nx"), // anybody may type that
		ToolOutput(call, "Notice from the script with cell ID x. "+noticeRule+"\nx"),
		ToolOutput(call, "Script completed\nNotice from the script with cell ID 1. "+noticeRule+"\nx"), call, {},
	} {
		if cell, text, ok := it.Notice(); ok {
			t.Errorf("%+v is taken for a notice: %d, %q", it, cell, text)
		}
	}
}
