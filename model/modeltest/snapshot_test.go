package modeltest

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

func user(text string) codexapi.Item {
	return codexapi.Item{Type: "message", Role: "user", Content: []codexapi.ContentPart{{Type: "input_text", Text: text}}}
}

// conversation is three requests: the second carries the first and adds
// the call, its output and the answer's prompt; the third changes the
// tools, so it starts a new window.
func conversation() []model.Prompt {
	tools := []codexapi.Tool{{Type: "function", Name: "read_file"}}
	reasoning := codexapi.Item{Type: "reasoning", ID: "rs_1", EncryptedContent: "gAAAA…",
		Summary: []codexapi.ContentPart{{Type: "summary_text", Text: "先读文件"}}}
	call := Call("call_x7", "read_file", `{"path":"a.txt"}`)
	out := codexapi.Item{Type: "function_call_output", CallID: "call_x7", Output: "第一行\n第二行\n"}
	p1 := model.Prompt{Model: "m", Tools: tools, Reasoning: &codexapi.Reasoning{Effort: "low"},
		Input: []codexapi.Item{{Type: "message", Role: "developer",
			Content: []codexapi.ContentPart{{Type: "input_text", Text: "回答只用一句话。"}}}, user("a.txt 写了什么？")}}
	p2 := p1
	p2.Input = append(append([]codexapi.Item(nil), p1.Input...), reasoning, call, out)
	p3 := p2
	p3.Tools = nil
	p3.Input = append(append([]codexapi.Item(nil), p2.Input...), Message("final_answer", "两行字。"), user(strings.Repeat("长", 200)))
	return []model.Prompt{p1, p2, p3}
}

func TestSnapshot(t *testing.T) {
	MatchSnapshot(t, "conversation", conversation())
}

// A request that changed shows the lines that differ, not the whole
// snapshot to compare by eye.
func TestSnapshotDiff(t *testing.T) {
	t.Setenv(UpdateSnapshots, "") // a snapshot this test must not take, even under make snapshots
	p := conversation()
	p[1].Input[2], p[1].Input[3] = p[1].Input[3], p[1].Input[2] // the call before the reasoning
	f := &failures{}
	MatchSnapshot(f, "conversation", p)
	if len(f.errs) != 1 {
		t.Fatalf("failures = %q", f.errs)
	}
	want := `  -- request 2 --
- 02 reasoning: 先读文件 <ENCRYPTED>
- 03 function_call <CALL 1> read_file {"path":"a.txt"}
+ 02 function_call <CALL 1> read_file {"path":"a.txt"}
+ 03 reasoning: 先读文件 <ENCRYPTED>
  04 function_call_output <CALL 1>: 第一行
     | 第二行
  …
`
	if !strings.HasSuffix(f.errs[0], "\n"+want) {
		t.Errorf("got:\n%s\nwant it to end:\n%s", f.errs[0], want)
	}
}

// A picture in a result is one word in a snapshot, not its base64.
// Lesson 59.
func TestSnapshotImage(t *testing.T) {
	out := codexapi.ToolResult(codexapi.Item{CallID: "a"}, codexapi.Result{Parts: []codexapi.ContentPart{
		codexapi.ImagePart("data:image/png;base64,AAAA"), codexapi.TextPart("one pixel")}})
	got := Snapshot([]model.Prompt{{Input: []codexapi.Item{user("look"), Call("a", "view_image", "{}"), out}}})
	if want := "02 function_call_output <CALL 1>: [image]\n   | one pixel\n"; !strings.Contains(got, want) {
		t.Errorf("got:\n%s\nwant in it:\n%s", got, want)
	}
}
