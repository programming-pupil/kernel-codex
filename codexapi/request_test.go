package codexapi

import (
	"encoding/json"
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
