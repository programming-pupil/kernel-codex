package codexapi

import (
	"encoding/json"
	"testing"
)

// TestContextOutput: an output that answers no call goes out without a
// call_id, not with an empty one, and reads back as what it is; it is no tool's
// output to whatever pairs those with their calls. Lesson 82.
func TestContextOutput(t *testing.T) {
	it := ContextOutput("open_file", "")
	b, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"type":"function_call_output","name":"open_file","namespace":"agent","output":""}`
	if string(b) != want {
		t.Errorf("it goes out as\n%s\nwant\n%s", b, want)
	}
	var back Item
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	for _, it := range []Item{it, back} {
		if !it.IsContextOutput() || it.IsToolOutput() || it.IsToolCall() {
			t.Errorf("%+v: a context output %v, a tool's %v, a call %v", it, it.IsContextOutput(), it.IsToolOutput(), it.IsToolCall())
		}
	}
	if FunctionCallOutput("c1", "").IsContextOutput() {
		t.Error("the answer to a call is taken for one")
	}
}
