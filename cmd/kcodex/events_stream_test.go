package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// streamedReply is a short reply as the API streams it: a commentary
// message, then a call, each built from deltas.
var streamedReply = []string{
	`{"type":"response.created","response":{"id":"resp_1"}}`,
	`{"type":"response.in_progress","response":{"id":"resp_1"}}`,
	`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","phase":"commentary","content":[]}}`,
	`{"type":"response.output_text.delta","item_id":"msg_1","delta":"我先看"}`,
	`{"type":"response.output_text.delta","item_id":"msg_1","delta":" go.mod。"}`,
	`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"我先看 go.mod。"}]}}`,
	`{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","type":"function_call","status":"in_progress","arguments":"","call_id":"call_1","name":"read_file"}}`,
	`{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"path\":"}`,
	`{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"\"go.mod\"}"}`,
	`{"type":"response.output_item.done","output_index":1,"item":{"id":"fc_1","type":"function_call","status":"completed","arguments":"{\"path\":\"go.mod\"}","call_id":"call_1","name":"read_file"}}`,
	`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":148,"output_tokens":40}}}`,
}

func sseServer(t *testing.T, events []string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range events {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "test-key")
}

// TestDebugEventsStreamed runs debug events against a stream: the added
// events show up, the deltas print their text under the item, and each
// done says how many deltas built it.
func TestDebugEventsStreamed(t *testing.T) {
	sseServer(t, streamedReply)
	raw := filepath.Join(t.TempDir(), "reply.txt")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "events", "-raw", raw, "降到 1.21 会怎样？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"← output_item.added message",
		"\n          我先看 go.mod。\n",
		"← output_item.done  message",
		"(2 deltas,",
		"\n          {\"path\":\"go.mod\"}\n",
		"← completed         resp_1, usage: input 148",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout is missing %q:\n%s", want, out)
		}
	}
	saved, err := os.ReadFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), `"stream": true`) || !strings.Contains(string(saved), "data: "+streamedReply[0]) {
		t.Errorf("-raw saved:\n%s", saved)
	}
}

// Cut short, debug events says so and fails.
func TestDebugEventsCutShort(t *testing.T) {
	sseServer(t, streamedReply[:5])
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "events", "降到 1.21 会怎样？"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "stream closed before response.completed") {
		t.Errorf("stderr: %s", stderr.String())
	}
}
