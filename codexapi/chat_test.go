package codexapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// chunks writes Chat Completions chunks the way a server streams them: a
// "data:" line each, a blank line, no "event:" line.
func chunks(data ...string) string {
	var b strings.Builder
	for _, d := range data {
		b.WriteString("data: " + d + "\n\n")
	}
	return b.String()
}

// A reply that reasons, says something, and calls two tools whose
// arguments come in pieces, the second call's before the first is done;
// then the usage, then [DONE].
var chatToolCalls = []string{
	`{"id":"chatcmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":"先看"}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"reasoning_content":"文件。"}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"我来读。"}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read_file","arguments":""}}]}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":"}}]}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\".\"}"}}]}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\"}"}}]}}]}`,
	`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	`{"id":"chatcmpl-1","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150,"prompt_tokens_details":{"cached_tokens":64},"completion_tokens_details":{"reasoning_tokens":12}}}`,
	`[DONE]`,
}

// TestChatStream: a streamed Chat Completions reply comes out as the
// events a Responses reply gives, items in the order they began, each
// call's arguments whole; the request goes to /chat/completions and asks
// for the usage.
func TestChatStream(t *testing.T) {
	var body map[string]any
	var path, accept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, accept = r.URL.Path, r.Header.Get("Accept")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, chunks(chatToolCalls...))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test"}
	s, err := c.ChatStream(context.Background(), ChatRequest{Model: "m", Messages: []ChatMessage{{Role: "user", Content: ptr("读 a.txt")}}})
	if err != nil {
		t.Fatal(err)
	}
	events, err := recvAll(s)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Recv: %v, want io.EOF after Completed", err)
	}
	want := "Created OutputItemAdded ReasoningTextDelta ReasoningTextDelta OutputItemAdded OutputTextDelta " +
		"OutputItemAdded FunctionCallArgumentsDelta OutputItemAdded FunctionCallArgumentsDelta FunctionCallArgumentsDelta " +
		"OutputItemDone OutputItemDone OutputItemDone OutputItemDone Completed"
	if got := kinds(events); got != want {
		t.Errorf("events:\n got %s\nwant %s", got, want)
	}
	var done []Item
	var completed Completed
	for _, ev := range events {
		switch ev := ev.(type) {
		case OutputItemDone:
			done = append(done, ev.Item)
		case Completed:
			completed = ev
		}
	}
	if len(done) != 4 {
		t.Fatalf("%d items, want 4", len(done))
	}
	if r := done[0]; r.Type != "reasoning" || r.Content[0].Type != "reasoning_text" || r.Content[0].Text != "先看文件。" {
		t.Errorf("reasoning: %+v", r)
	}
	if m := done[1]; m.Type != "message" || m.Role != "assistant" || m.Content[0].Text != "我来读。" {
		t.Errorf("message: %+v", m)
	}
	if a := done[2]; a.Type != "function_call" || a.CallID != "call_a" || a.Name != "read_file" || a.Arguments != `{"path":"a.txt"}` {
		t.Errorf("first call: %+v", a)
	}
	if b := done[3]; b.CallID != "call_b" || b.Name != "list_dir" || b.Arguments != `{"path":"."}` {
		t.Errorf("second call: %+v", b)
	}
	u := completed.Usage
	if completed.ResponseID != "chatcmpl-1" || u == nil || u.InputTokens != 120 || u.OutputTokens != 30 ||
		u.InputTokensDetails.CachedTokens != 64 || u.OutputTokensDetails.ReasoningTokens != 12 {
		t.Errorf("completed: %+v, usage %+v", completed, u)
	}
	if path != "/v1/chat/completions" || accept != "text/event-stream" {
		t.Errorf("sent to %s, Accept %q", path, accept)
	}
	if body["stream"] != true || body["store"] != false {
		t.Errorf("stream, store: %v, %v", body["stream"], body["store"])
	}
	if o, _ := body["stream_options"].(map[string]any); o["include_usage"] != true {
		t.Errorf("stream_options: %v; want include_usage true", body["stream_options"])
	}
}

// TestChatDecoder: the dialects and the ways a reply ends.
func TestChatDecoder(t *testing.T) {
	text := func(s string) string {
		return `{"id":"c","choices":[{"index":0,"delta":{"content":"` + s + `"}}]}`
	}
	stop := `{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	for _, tt := range []struct {
		name   string
		data   []string
		end    bool   // the stream ends after data, no [DONE]
		want   string // the kinds of the events
		check  func(t *testing.T, events []Event)
		errHas string
	}{
		{name: "reasoning, Codex's old name", data: []string{
			`{"id":"c","choices":[{"index":0,"delta":{"reasoning":"想"}}]}`, text("好"), stop, `[DONE]`},
			want: "Created OutputItemAdded ReasoningTextDelta OutputItemAdded OutputTextDelta OutputItemDone OutputItemDone Completed",
			check: func(t *testing.T, events []Event) {
				if r := events[5].(OutputItemDone).Item; r.Content[0].Text != "想" {
					t.Errorf("reasoning %q", r.Content[0].Text)
				}
			}},
		{name: "DeepSeek's cache hits", data: []string{text("好"), stop,
			`{"id":"c","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":2,"prompt_cache_hit_tokens":96,"prompt_cache_miss_tokens":4}}`, `[DONE]`},
			want: "Created OutputItemAdded OutputTextDelta OutputItemDone Completed",
			check: func(t *testing.T, events []Event) {
				if u := events[4].(Completed).Usage; u.InputTokensDetails.CachedTokens != 96 || u.TotalTokens != 102 {
					t.Errorf("usage %+v", u)
				}
			}},
		{name: "no [DONE] after finish_reason", data: []string{text("好"), stop}, end: true,
			want: "Created OutputItemAdded OutputTextDelta OutputItemDone Completed"},
		{name: "cut short: no finish_reason", data: []string{text("好")}, end: true,
			want: "Created OutputItemAdded OutputTextDelta"},
		{name: "output limit", data: []string{text("好"), `{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`, `[DONE]`},
			want: "Created OutputItemAdded OutputTextDelta", errHas: "response.incomplete length"},
		{name: "error chunk", data: []string{`{"error":{"code":"server_error","message":"boom"}}`},
			want: "", errHas: "error server_error: boom"},
		{name: "calls without index", data: []string{
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"id":"call_a","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}`,
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"function":{"arguments":"th\":\"a\"}"}}]}}]}`,
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"id":"call_b","type":"function","function":{"name":"list_dir","arguments":"{}"}}]}}]}`,
			`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, `[DONE]`},
			want: "Created OutputItemAdded FunctionCallArgumentsDelta FunctionCallArgumentsDelta OutputItemAdded FunctionCallArgumentsDelta OutputItemDone OutputItemDone Completed",
			check: func(t *testing.T, events []Event) {
				if a := events[6].(OutputItemDone).Item; a.Arguments != `{"path":"a"}` {
					t.Errorf("first call %+v", a)
				}
			}},
		{name: "a custom tool call", data: []string{
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"custom","custom":{"name":"apply_patch","input":"x"}}]}}]}`},
			want: "", errHas: `a tool call of type "custom"`},
		{name: "a call without a name", data: []string{
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"arguments":"{}"}}]}}]}`,
			`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, `[DONE]`},
			want: "Created OutputItemAdded FunctionCallArgumentsDelta", errHas: `tool call "call_a" has no name`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := &chatDecoder{}
			var events []Event
			var err error
			for _, data := range tt.data {
				var evs []Event
				if evs, err = d.next(data); err != nil {
					break
				}
				events = append(events, evs...)
			}
			if err == nil && tt.end {
				var evs []Event
				evs, err = d.end()
				events = append(events, evs...)
			}
			if got := kinds(events); got != tt.want {
				t.Errorf("events:\n got %s\nwant %s", got, tt.want)
			}
			if tt.errHas == "" && err != nil || tt.errHas != "" && (err == nil || !strings.Contains(err.Error(), tt.errHas)) {
				t.Errorf("error %v, want one with %q", err, tt.errHas)
			}
			if tt.check != nil && err == nil && kinds(events) == tt.want {
				tt.check(t, events)
			}
		})
	}
}

// TestChatWhole: a server that ignores stream true and sends the whole
// reply as one JSON body gives the same items.
func TestChatWhole(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-2","object":"chat.completion","choices":[{"index":0,"finish_reason":"tool_calls",`+
			`"message":{"role":"assistant","content":"读一下","reasoning_content":"先读","tool_calls":[`+
			`{"id":"call_a","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a\"}"}}]}}],`+
			`"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	s, err := c.ChatStream(context.Background(), ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	events, err := recvAll(s)
	want := "Created OutputItemAdded ReasoningTextDelta OutputItemAdded OutputTextDelta OutputItemAdded FunctionCallArgumentsDelta " +
		"OutputItemDone OutputItemDone OutputItemDone Completed"
	if !errors.Is(err, io.EOF) || kinds(events) != want {
		t.Fatalf("got %s, %v\nwant %s", kinds(events), err, want)
	}
	if call := events[9].(OutputItemDone).Item; call.CallID != "call_a" || call.Arguments != `{"path":"a"}` {
		t.Errorf("call %+v", call)
	}
}

func ptr[T any](v T) *T { return &v }
