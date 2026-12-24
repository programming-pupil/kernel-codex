package codexapi

import (
	"encoding/json"
	"reflect"
	"testing"
)

// dot is a PNG of one pixel, as a data URL.
const dot = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAAAAAA6fptVAAAACklEQVR42mNgAAAAAgAB5Sfe/AAAAABJRU5ErkJggg=="

// TestResultJSON: what a result looks like in a request and in a
// session's file, and that it comes back the same: text as a string, as
// every result was before, parts as an array, a picture in it with
// nothing but its URL.
func TestResultJSON(t *testing.T) {
	call := Item{Type: "function_call", CallID: "call_a", Name: "view_image", Arguments: "{}"}
	custom := Item{Type: "custom_tool_call", CallID: "call_b", Name: "draw"}
	for _, tt := range []struct {
		name string
		item Item
		want string
	}{
		{"text", ToolResult(call, Result{Text: "ok"}),
			`{"type":"function_call_output","call_id":"call_a","output":"ok"}`},
		{"no text", ToolResult(call, Result{}),
			`{"type":"function_call_output","call_id":"call_a","output":""}`},
		{"a picture", ToolResult(call, Result{Parts: []ContentPart{ImagePart(dot), TextPart("one pixel")}}),
			`{"type":"function_call_output","call_id":"call_a","output":[` +
				`{"type":"input_image","image_url":"` + dot + `"},{"type":"input_text","text":"one pixel"}]}`},
		{"no parts", ToolResult(call, Result{Parts: []ContentPart{}}),
			`{"type":"function_call_output","call_id":"call_a","output":[]}`},
		{"of a custom tool", ToolResult(custom, Result{Parts: []ContentPart{ImagePart(dot)}}),
			`{"type":"custom_tool_call_output","call_id":"call_b","output":[{"type":"input_image","image_url":"` + dot + `"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(tt.item)
			if err != nil || string(b) != tt.want {
				t.Fatalf("%v\n got %s\nwant %s", err, b, tt.want)
			}
			var back Item
			if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, tt.item) {
				t.Errorf("read back: %v\n got %+v\nwant %+v", err, back, tt.item)
			}
		})
	}
}

// TestItemReadBack: reading an item into one that was used leaves nothing
// of the old result, and items that have none read as they always did.
func TestItemReadBack(t *testing.T) {
	it := ToolResult(Item{CallID: "a"}, Result{Parts: []ContentPart{TextPart("old")}})
	if err := json.Unmarshal([]byte(`{"type":"function_call_output","call_id":"b","output":"new"}`), &it); err != nil {
		t.Fatal(err)
	}
	if it.Output != "new" || it.OutputParts != nil || it.CallID != "b" {
		t.Errorf("%+v", it)
	}
	if err := json.Unmarshal([]byte(`{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}`), &it); err != nil {
		t.Fatal(err)
	}
	if it.Output != "" || len(it.Content) != 1 || it.Content[0].Text != "hi" {
		t.Errorf("%+v", it)
	}
	if err := json.Unmarshal([]byte(`{"type":"function_call_output","call_id":"c","output":7}`), &it); err == nil {
		t.Error("a number was taken for a result")
	}
}

// TestResultString: text for people, never the base64.
func TestResultString(t *testing.T) {
	for _, tt := range []struct {
		r    Result
		want string
	}{
		{Result{Text: "ok\n"}, "ok\n"},
		{Result{Parts: []ContentPart{ImagePart(dot), TextPart("one pixel")}}, "[image]\none pixel"},
		{Result{}, ""},
	} {
		if got := tt.r.String(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.r, got, tt.want)
		}
	}
	if (Result{Text: "[image]"}).HasImage() || !(Result{Parts: []ContentPart{TextPart("a"), ImagePart(dot)}}).HasImage() {
		t.Error("HasImage")
	}
}
