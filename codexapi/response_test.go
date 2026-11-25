package codexapi

import (
	"encoding/json"
	"os"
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
