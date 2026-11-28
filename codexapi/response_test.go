package codexapi

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestResponseJSON reads a real reply (recorded from the OpenAI API; only the
// long encrypted_content was trimmed) and checks what kcodex takes from it.
func TestResponseJSON(t *testing.T) {
	data, err := os.ReadFile("testdata/response.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.Status != "completed" {
		t.Errorf("status = %q, want completed", r.Status)
	}
	// Two output items: the model's thinking, then its answer.
	if len(r.Output) != 2 || r.Output[0].Type != "reasoning" || r.Output[1].Type != "message" {
		t.Fatalf("output types = %v, want [reasoning message]", types(r.Output))
	}
	want := "用标准库 `strconv.Atoi`，例如 `n, err := strconv.Atoi(\"123\")`，它会返回整数和可能的转换错误。"
	if got := r.OutputText(); got != want {
		t.Errorf("OutputText() = %q, want %q", got, want)
	}
	u := r.Usage
	if u == nil || u.InputTokens != 36 || u.OutputTokens != 79 || u.OutputTokensDetails.ReasoningTokens != 42 {
		t.Errorf("usage = %+v, want input 36, output 79, reasoning 42", u)
	}
}

func TestOutputTextSkipsOtherItems(t *testing.T) {
	r := Response{Output: []Item{
		{Type: "reasoning"},
		{Type: "message", Role: "assistant", Content: []ContentPart{
			{Type: "output_text", Text: "a"}, {Type: "refusal", Text: "x"}, {Type: "output_text", Text: "b"},
		}},
		{Type: "message", Role: "user", Content: []ContentPart{{Type: "input_text", Text: "y"}}},
	}}
	if got := r.OutputText(); got != "ab" {
		t.Errorf("OutputText() = %q, want %q", got, "ab")
	}
}

func types(items []Item) []string {
	var s []string
	for _, it := range items {
		s = append(s, it.Type)
	}
	return s
}

// TestResponseFunctionCalls reads a real reply in which the model thought
// first and then asked for three files at once.
func TestResponseFunctionCalls(t *testing.T) {
	data, err := os.ReadFile("testdata/response_function_call.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	want := []string{"reasoning", "function_call", "function_call", "function_call"}
	if got := types(r.Output); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("output types = %v, want %v", got, want)
	}
	calls := r.FunctionCalls()
	paths := []string{`{"path": "go.mod"}`, `{"path": ".github/workflows/ci.yml"}`, `{"path": "Makefile"}`}
	for i, c := range calls {
		if c.Name != "read_file" || c.Arguments != paths[i] || !strings.HasPrefix(c.CallID, "call_") {
			t.Errorf("call %d = %s %s %s, want read_file %s call_…", i, c.Name, c.Arguments, c.CallID, paths[i])
		}
	}
	if r.OutputText() != "" {
		t.Errorf("OutputText() = %q, want no answer yet", r.OutputText())
	}
}

// TestOutputItemsGoBackAsTheyCame checks that the reply's items, written
// out again for the next request, keep what the API needs: the reasoning
// item's id, summary and encrypted_content, and each call's call_id.
func TestOutputItemsGoBackAsTheyCame(t *testing.T) {
	data, err := os.ReadFile("testdata/response_function_call.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(r.Output[:2])
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"reasoning","id":"rs_06b48a7f3352c48c016b083183b4e487d0a3f7be7f3fae2cce",` +
		`"encrypted_content":"gAAAAABrCDGDUMbqUrb_o28-…(trimmed)","summary":[]},` +
		`{"type":"function_call","id":"fc_06b48a7f3352c48c016b083183c6ac87d08e2b35d53f0faa2f","status":"completed",` +
		`"call_id":"call_13b2a86de366458081bb88b56061c13c","name":"read_file","arguments":"{\"path\": \"go.mod\"}"}]`
	if string(got) != want {
		t.Errorf("\n got: %s\nwant: %s", got, want)
	}
}

// TestMessageGoesBackAsItCame reads a real reply whose model message comes
// before the tool calls, and writes that message out again: phase, id,
// status and the output_text part's annotations and logprobs, [] included,
// all stay as they came.
func TestMessageGoesBackAsItCame(t *testing.T) {
	data, err := os.ReadFile("testdata/chat_reply1_commentary.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(r.Output[1])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"message","id":"msg_0a47ca85b7e9a0e7016b0a51a030f087d09c0c5bc5ab484a18","status":"completed",` +
		`"role":"assistant","content":[{"type":"output_text",` +
		`"text":"我会同时检查 ` + "`go.mod`、`Makefile` 和 `.github/workflows/ci.yml`" + `，确认降到 Go 1.21 是否与项目及 CI 配置兼容。",` +
		`"annotations":[],"logprobs":[]}],"phase":"commentary"}`
	if string(got) != want {
		t.Errorf("\n got: %s\nwant: %s", got, want)
	}
}

// TestFinalAnswer reads two real replies of one turn. The first one has a
// note before the tool calls (phase commentary): text, but no answer yet.
// The second one has the answer (phase final_answer).
func TestFinalAnswer(t *testing.T) {
	for _, tt := range []struct {
		file, outputText, finalAnswer string
	}{
		{"chat_reply1_commentary.json", "我会同时检查", ""},
		{"chat_reply2_answer.json", "从这三份文件看", "从这三份文件看"},
	} {
		data, err := os.ReadFile("testdata/" + tt.file)
		if err != nil {
			t.Fatal(err)
		}
		var r Response
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		if got := r.OutputText(); !strings.HasPrefix(got, tt.outputText) {
			t.Errorf("%s: OutputText() = %q, want it to start with %q", tt.file, got, tt.outputText)
		}
		if got := r.FinalAnswer(); !strings.HasPrefix(got, tt.finalAnswer) || (tt.finalAnswer == "") != (got == "") {
			t.Errorf("%s: FinalAnswer() = %q, want it to start with %q", tt.file, got, tt.finalAnswer)
		}
	}
}

func TestIsFinalAnswer(t *testing.T) {
	text := []ContentPart{{Type: "output_text", Text: "答案"}}
	tests := []struct {
		name string
		item Item
		want bool
	}{
		{"final_answer", Item{Type: "message", Role: "assistant", Phase: "final_answer", Content: text}, true},
		{"commentary", Item{Type: "message", Role: "assistant", Phase: "commentary", Content: text}, false},
		{"partial_answer", Item{Type: "message", Role: "assistant", Phase: "partial_answer", Content: text}, false},
		{"no phase, with text", Item{Type: "message", Role: "assistant", Content: text}, true},
		{"no phase, no text", Item{Type: "message", Role: "assistant"}, false},
		{"user message", UserMessage("答案"), false},
		{"reasoning", Item{Type: "reasoning"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.item.IsFinalAnswer(); got != tt.want {
				t.Errorf("IsFinalAnswer() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestInputTransformations reads a real reply to the second turn, sent with
// reasoning.context current_turn: the server dropped both reasoning items
// of the first turn, and the reply says so.
func TestInputTransformations(t *testing.T) {
	data, err := os.ReadFile("testdata/chat_reply3_current_turn.json")
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.Reasoning == nil || r.Reasoning.Context != "current_turn" {
		t.Errorf("reasoning = %+v, want context current_turn", r.Reasoning)
	}
	want := []InputTransformation{
		{Action: "removed", ID: "rs_0a47ca85b7e9a0e7016b0a51a027c487d0a874cc9134016781", Reason: "turn_boundary", Type: "reasoning"},
		{Action: "removed", ID: "rs_0a47ca85b7e9a0e7016b0a51a3dd5487d0be3f549eb99d13f5", Reason: "turn_boundary", Type: "reasoning"},
	}
	if len(r.InputTransformations) != len(want) {
		t.Fatalf("input_transformations = %+v, want %+v", r.InputTransformations, want)
	}
	for i := range want {
		if r.InputTransformations[i] != want[i] {
			t.Errorf("input_transformations[%d] = %+v, want %+v", i, r.InputTransformations[i], want[i])
		}
	}
}
