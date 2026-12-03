package codexapi

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestRequestParamsJSON pins where Lesson 24's fields go, in Codex's order:
// service_tier among the routing fields, right after stream; the summary
// inside reasoning; text after store. What is not set is left out.
func TestRequestParamsJSON(t *testing.T) {
	tests := []struct {
		name string
		req  ResponsesRequest
		want string
	}{
		{"all set",
			ResponsesRequest{Model: "gpt-6-luna", ServiceTier: "priority", Input: []Item{UserMessage("hi")},
				Reasoning: &Reasoning{Effort: "low", Summary: "auto"}, Text: &TextControls{Verbosity: "low"}},
			`{"model":"gpt-6-luna","stream":false,"service_tier":"priority",` +
				`"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],` +
				`"reasoning":{"effort":"low","summary":"auto"},"store":false,"text":{"verbosity":"low"}}`},
		{"no effort: left out, as Codex leaves out None",
			ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("hi")},
				Reasoning: &Reasoning{Summary: "detailed"}},
			`{"model":"gpt-6-luna","stream":false,` +
				`"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],` +
				`"reasoning":{"summary":"detailed"},"store":false}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.req)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("request body\n got: %s\nwant: %s", got, tt.want)
			}
		})
	}
}

// TestConfigurationUpdateJSON pins the item that changes the effort: its
// type and reasoning.effort, nothing else (OpenAI's prompt caching guide
// shows the same two fields).
func TestConfigurationUpdateJSON(t *testing.T) {
	got, err := json.Marshal(ConfigurationUpdate("high"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"configuration_update","reasoning":{"effort":"high"}}`; string(got) != want {
		t.Errorf("\n got: %s\nwant: %s", got, want)
	}
	var back Item
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatal(err)
	}
	if back.Reasoning.Effort != "high" {
		t.Errorf("read back: %+v", back)
	}
}

// TestDecodeReasoningEvents decodes the events of a reasoning summary, as
// the OpenAI API reference shows them: a part opens, its text comes in
// pieces, then whole.
func TestDecodeReasoningEvents(t *testing.T) {
	tests := []struct {
		name string
		data string
		want Event
	}{
		{"part added",
			`{"type":"response.reasoning_summary_part.added","item_id":"rs_1","output_index":0,"summary_index":1,"part":{"type":"summary_text","text":""},"sequence_number":3}`,
			ReasoningSummaryPartAdded{ItemID: "rs_1", SummaryIndex: 1}},
		{"text delta",
			`{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":1,"delta":"**读文件**","sequence_number":4}`,
			ReasoningSummaryTextDelta{ItemID: "rs_1", SummaryIndex: 1, Delta: "**读文件**"}},
		{"text done",
			`{"type":"response.reasoning_summary_text.done","item_id":"rs_1","output_index":0,"summary_index":1,"text":"**读文件**\n\n先看 go.mod。","sequence_number":9}`,
			ReasoningSummaryTextDone{ItemID: "rs_1", SummaryIndex: 1, Text: "**读文件**\n\n先看 go.mod。"}},
		{"the reasoning itself",
			`{"type":"response.reasoning_text.delta","item_id":"rs_1","output_index":0,"content_index":0,"delta":"想一想","sequence_number":5}`,
			ReasoningTextDelta{ItemID: "rs_1", Delta: "想一想"}},
		{"part done: the text done has it all",
			`{"type":"response.reasoning_summary_part.done","item_id":"rs_1","summary_index":1,"part":{"type":"summary_text","text":"…"}}`,
			nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeEvent(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %#v\nwant %#v", got, tt.want)
			}
		})
	}
}
