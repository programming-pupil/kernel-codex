package history

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestRecordKeepsOrder records two turns and gets back every item, in the
// order recorded.
func TestRecordKeepsOrder(t *testing.T) {
	var h History
	h.Record(codexapi.DeveloperMessage("回答一句话。"), codexapi.UserMessage("问题 1"))
	h.Record(
		codexapi.Item{Type: "reasoning", ID: "rs_1", EncryptedContent: "gAAA"},
		codexapi.Item{Type: "message", Role: "assistant", Phase: "final_answer",
			Content: []codexapi.ContentPart{{Type: "output_text", Text: "答案 1"}}},
	)
	h.Record(codexapi.UserMessage("问题 2"))

	got := h.ForPrompt()
	want := []string{"developer", "user", "reasoning", "assistant final_answer", "user"}
	if len(got) != len(want) || h.Len() != len(want) {
		t.Fatalf("got %d items (Len %d), want %d", len(got), h.Len(), len(want))
	}
	for i, it := range got {
		var s string
		switch it.Type {
		case "message":
			s = it.Role
			if it.Phase != "" {
				s += " " + it.Phase
			}
		default:
			s = it.Type
		}
		if s != want[i] {
			t.Errorf("item %d = %s, want %s", i, s, want[i])
		}
	}
}

// TestForPromptIsACopy changes everything it can reach in what ForPrompt
// returned, and in what it passed to Record: the history stays the same.
func TestForPromptIsACopy(t *testing.T) {
	var h History
	msg := codexapi.Item{Type: "message", Role: "assistant", Phase: "commentary",
		Content: []codexapi.ContentPart{{Type: "output_text", Text: "我先看 go.mod。", Annotations: json.RawMessage(`[]`)}}}
	h.Record(msg)
	before, _ := json.Marshal(h.ForPrompt())

	msg.Content[0].Text = "changed by the caller"
	items := h.ForPrompt()
	items[0].Phase = "final_answer"
	items[0].Content[0].Text = "changed by a reader"
	items[0].Content[0].Annotations[0] = 'x'
	_ = append(items, codexapi.UserMessage("extra"))

	after, _ := json.Marshal(h.ForPrompt())
	if string(after) != string(before) {
		t.Errorf("history changed\nbefore: %s\n after: %s", before, after)
	}
}

// TestForPromptCopiesParts: as TestForPromptIsACopy, for a result made of
// parts. Lesson 59.
func TestForPromptCopiesParts(t *testing.T) {
	var h History
	out := codexapi.ToolResult(codexapi.Item{CallID: "a"},
		codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart("data:image/png;base64,AAAA")}})
	h.Record(out)
	before, _ := json.Marshal(h.ForPrompt())
	out.OutputParts[0].ImageURL = "changed by the tool"
	h.ForPrompt()[0].OutputParts[0].ImageURL = "changed by a reader"
	if after, _ := json.Marshal(h.ForPrompt()); string(after) != string(before) {
		t.Errorf("history changed\nbefore: %s\n after: %s", before, after)
	}
}

// TestActionIsTheHistorys: what a search was for (Lesson 63) is the
// history's own, as every slice in an item is: neither who recorded it nor
// who reads it changes it.
func TestActionIsTheHistorys(t *testing.T) {
	it := codexapi.Item{Type: "web_search_call", Action: json.RawMessage(`{"type":"search","query":"go"}`)}
	want := string(it.Action)
	var h History
	h.Record(it)
	it.Action[2] = 'X'
	h.ForPrompt()[0].Action[2] = 'Y'
	if got := string(h.ForPrompt()[0].Action); got != want {
		t.Errorf("the action is %s, want %s", got, want)
	}
}

// TestReplace: all of it gives way, and to the caller's items no more than
// Record would. What was read before stays as it was. Lesson 95.
func TestReplace(t *testing.T) {
	var h History
	h.Record(codexapi.UserMessage("一"), codexapi.UserMessage("二"), codexapi.UserMessage("三"))
	before := h.ForPrompt()
	short := []codexapi.Item{codexapi.UserMessage("二"), codexapi.UserMessage("摘要")}
	h.Replace(short...)
	short[0].Content[0].Text = "changed by the caller"
	h.Record(codexapi.UserMessage("四"))
	var got string
	for _, it := range h.ForPrompt() {
		got += it.Content[0].Text + " "
	}
	if got != "二 摘要 四 " || h.Len() != 3 || before[0].Content[0].Text != "一" || len(before) != 3 {
		t.Errorf("history %q (Len %d); read before: %d items, the first %q", got, h.Len(), len(before), before[0].Content[0].Text)
	}
}

// TestShorten: the results of the calls named are others, in their places; what a script
// said since, with the same id, is not one; nor is anything else another, or the caller's.
// Lesson 101.
func TestShorten(t *testing.T) {
	var h History
	script := codexapi.Item{Type: "custom_tool_call", CallID: "c2", Name: "exec"}
	h.Record(codexapi.UserMessage("一"), codexapi.Item{Type: "function_call", CallID: "c1", Name: "read"}, script,
		codexapi.FunctionCallOutput("c1", "all of it"), codexapi.ScriptNotice(script, 3, "half way"), codexapi.ToolOutput(script, "done"), codexapi.ScriptNotice(script, 3, "the end"))
	before := h.ForPrompt()
	parts := codexapi.Item{Type: "function_call_output", CallID: "c1", OutputParts: []codexapi.ContentPart{codexapi.TextPart("a")}}
	short := []codexapi.Item{codexapi.ToolOutput(script, "d"), parts, codexapi.FunctionCallOutput("c9", "x"), codexapi.FunctionCallOutput("", "x")}
	if n := h.Shorten(short...); n != 2 {
		t.Errorf("%d places, want 2", n)
	}
	parts.OutputParts[0].Text = "changed by the caller"
	for i, it := range h.ForPrompt() {
		want := before[i]
		switch i {
		case 3:
			want.Output, want.OutputParts = "", []codexapi.ContentPart{codexapi.TextPart("a")}
		case 5:
			want.Output = "d"
		}
		if !reflect.DeepEqual(it, want) {
			t.Errorf("item %d is %+v, want %+v", i, it, want)
		}
	}
	if before[3].Output != "all of it" {
		t.Error("what was read before is another")
	}
}
