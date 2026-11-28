package codexapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRequestJSON pins the exact bytes kcodex sends: field order, roles,
// content types, and "store":false written out even though it is false.
func TestRequestJSON(t *testing.T) {
	req := ResponsesRequest{
		Model: "gpt-6-luna",
		Input: []Item{
			DeveloperMessage("回答一句话。"),
			UserMessage("Go 里怎么把字符串转成整数？"),
		},
	}
	got, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"gpt-6-luna","stream":false,"input":[` +
		`{"type":"message","role":"developer","content":[{"type":"input_text","text":"回答一句话。"}]},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"Go 里怎么把字符串转成整数？"}]}` +
		`],"store":false}`
	if string(got) != want {
		t.Errorf("request body\n got: %s\nwant: %s", got, want)
	}
}

// TestRequestWithToolsJSON pins a request that offers one tool: tools and
// reasoning sit between input and store, as in Codex.
func TestRequestWithToolsJSON(t *testing.T) {
	params := json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)
	req := ResponsesRequest{
		Model:     "gpt-6-luna",
		Input:     []Item{UserMessage("go.mod 里写的是哪个 Go 版本？")},
		Tools:     []Tool{FunctionTool("read_file", "读一个文件。", params)},
		Reasoning: &Reasoning{Effort: "high"},
	}
	got, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"gpt-6-luna","stream":false,"input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"go.mod 里写的是哪个 Go 版本？"}]}],` +
		`"tools":[{"type":"function","name":"read_file","description":"读一个文件。","strict":true,` +
		`"parameters":` + string(params) + `}],` +
		`"reasoning":{"effort":"high"},"store":false}`
	if string(got) != want {
		t.Errorf("request body\n got: %s\nwant: %s", got, want)
	}
}

// TestItemJSONRequiredFields checks that each kind of item keeps the fields
// the API requires even when they are empty.
func TestItemJSONRequiredFields(t *testing.T) {
	tests := []struct {
		name string
		item Item
		want string
	}{
		{"reasoning keeps an empty summary",
			Item{Type: "reasoning", ID: "rs_1", EncryptedContent: "gAAA"},
			`{"type":"reasoning","id":"rs_1","encrypted_content":"gAAA","summary":[]}`},
		{"function_call keeps its arguments",
			Item{Type: "function_call", ID: "fc_1", CallID: "call_1", Name: "read_file", Arguments: `{"path":"go.mod"}`},
			`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"read_file","arguments":"{\"path\":\"go.mod\"}"}`},
		{"function_call_output keeps an empty output",
			FunctionCallOutput("call_1", ""),
			`{"type":"function_call_output","call_id":"call_1","output":""}`},
		{"message has none of those fields",
			UserMessage("hi"),
			`{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.item)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("\n got: %s\nwant: %s", got, tt.want)
			}
		})
	}
}

// TestRequestReasoningContext pins where reasoning.context goes, and that an
// empty one is left out: the model then picks its default.
func TestRequestReasoningContext(t *testing.T) {
	for _, tt := range []struct{ context, want string }{
		{"current_turn", `"reasoning":{"effort":"high","context":"current_turn"}`},
		{"", `"reasoning":{"effort":"high"}`},
	} {
		req := ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("hi")},
			Reasoning: &Reasoning{Effort: "high", Context: tt.context}}
		got, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), tt.want) {
			t.Errorf("context %q: request body %s, want it to contain %s", tt.context, got, tt.want)
		}
	}
}
