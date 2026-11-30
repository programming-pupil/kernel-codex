package codexapi

import (
	"errors"
	"reflect"
	"testing"
)

func TestDecodeEvent(t *testing.T) {
	no := false
	tests := []struct {
		name string
		data string
		want Event
	}{
		{"created",
			`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","status":"in_progress","output":[]}}`,
			Created{ResponseID: "resp_1"}},
		{"output_item.added: a message with no text yet",
			`{"type":"response.output_item.added","output_index":1,"item":{"id":"msg_1","type":"message","status":"in_progress","content":[],"phase":"commentary","role":"assistant"}}`,
			OutputItemAdded{Item: Item{Type: "message", ID: "msg_1", Status: "in_progress", Role: "assistant", Phase: "commentary", Content: []ContentPart{}}}},
		{"output_text.delta",
			`{"type":"response.output_text.delta","item_id":"msg_1","output_index":1,"content_index":0,"delta":"我会","obfuscation":"x9"}`,
			OutputTextDelta{ItemID: "msg_1", Delta: "我会"}},
		{"function_call_arguments.delta",
			`{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":2,"delta":"{\"path\""}`,
			FunctionCallArgumentsDelta{ItemID: "fc_1", Delta: `{"path"`}},
		{"output_item.done",
			`{"type":"response.output_item.done","output_index":2,"item":{"id":"fc_1","type":"function_call","status":"completed","arguments":"{\"path\":\"go.mod\"}","call_id":"call_1","name":"read_file"}}`,
			OutputItemDone{Item: Item{Type: "function_call", ID: "fc_1", Status: "completed", CallID: "call_1", Name: "read_file", Arguments: `{"path":"go.mod"}`}}},
		{"completed, with end_turn",
			`{"type":"response.completed","response":{"id":"resp_1","status":"completed","end_turn":false,"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
			Completed{ResponseID: "resp_1", EndTurn: &no, Usage: &Usage{InputTokens: 10, OutputTokens: 2, TotalTokens: 12}}},
		{"in_progress: not needed", `{"type":"response.in_progress","response":{"id":"resp_1"}}`, nil},
		{"output_text.done: the done item has the text", `{"type":"response.output_text.done","item_id":"msg_1","text":"我会…"}`, nil},
		{"a kind never seen before", `{"type":"response.new_tool_event","sequence_number":9}`, nil},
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

// Three ways a stream ends without a reply. The status was 200 OK long
// before, so the error has to come from the stream.
func TestDecodeEventErrors(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{"incomplete",
			`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`,
			"response.incomplete max_output_tokens: the reply stopped before it was finished"},
		{"failed",
			`{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"The server had an error."}}}`,
			"response.failed server_error: The server had an error."},
		{"failed, no error object",
			`{"type":"response.failed","response":{"id":"resp_1","status":"failed"}}`,
			"response.failed -: response.failed event received"},
		{"error, code at the top",
			`{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached.","param":null,"sequence_number":3}`,
			"error rate_limit_exceeded: Rate limit reached."},
		{"error, nested",
			`{"type":"error","error":{"code":"server_is_overloaded","message":"Try again later."}}`,
			"error server_is_overloaded: Try again later."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, err := decodeEvent(tt.data)
			var se *StreamError
			if ev != nil || !errors.As(err, &se) {
				t.Fatalf("got %v, %v; want a *StreamError", ev, err)
			}
			if err.Error() != tt.want {
				t.Errorf("error = %q\n want %q", err, tt.want)
			}
		})
	}
}

func TestDecodeEventMalformed(t *testing.T) {
	for _, data := range []string{`{"type":`, `[DONE]`, `{"type":"response.output_item.done"}`} {
		if ev, err := decodeEvent(data); err == nil {
			t.Errorf("decodeEvent(%q) = %v, nil; want an error", data, ev)
		}
	}
}

// A whole reply cut into events keeps end_turn, as a stream would.
func TestEventsEndTurn(t *testing.T) {
	no := false
	events := (&Response{ID: "resp_1", EndTurn: &no}).Events()
	c, ok := events[len(events)-1].(Completed)
	if !ok || c.EndTurn == nil || *c.EndTurn {
		t.Errorf("last event = %#v, want Completed with EndTurn false", events[len(events)-1])
	}
}
