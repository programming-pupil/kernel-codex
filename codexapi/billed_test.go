package codexapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Lesson 89: a reply that ended badly was billed all the same, and says how
// much, as long as it says how it ended.
func TestStreamErrorUsage(t *testing.T) {
	const usage = `"usage":{"input_tokens":31,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens":200,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":231}`
	for _, tt := range []struct{ name, data, code string }{
		{"max_output_tokens", `{"type":"response.incomplete","response":{"id":"r","status":"incomplete","service_tier":"fast","incomplete_details":{"reason":"max_output_tokens"},` + usage + `}}`, "max_output_tokens"},
		{"content_filter", `{"type":"response.incomplete","response":{"id":"r","status":"incomplete","service_tier":"fast","incomplete_details":{"reason":"content_filter"},` + usage + `}}`, "content_filter"},
		{"failed", `{"type":"response.failed","response":{"id":"r","status":"failed","service_tier":"fast","error":{"code":"server_error","message":"x"},` + usage + `}}`, "server_error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeEvent(tt.data)
			var se *StreamError
			if !errors.As(err, &se) || se.Code != tt.code {
				t.Fatalf("error %v", err)
			}
			if se.Usage.Total() != 231 || se.Usage.OutputTokens != 200 || se.ServiceTier != "fast" {
				t.Errorf("usage %+v, tier %q", se.Usage, se.ServiceTier)
			}
		})
	}
	_, err := decodeEvent(`{"type":"response.failed","response":{"id":"r","status":"failed","usage":null,"error":{"code":"x","message":"y"}}}`)
	var se *StreamError
	if !errors.As(err, &se) || se.Usage != nil {
		t.Errorf("one that says no usage: %v, %+v", err, se.Usage)
	}
}

// A reply the server searched the web for, recorded from the API in Lesson
// 63: beside the tokens, the search has a price of its own.
func TestCompletedSearches(t *testing.T) {
	data, err := os.ReadFile("testdata/web_search.sse")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		body, ok := strings.CutPrefix(line, "data: ")
		if !ok || !strings.Contains(body, `"type":"response.completed"`) {
			continue
		}
		ev, err := decodeEvent(body)
		if c, ok := ev.(Completed); err != nil || !ok || c.Searches != 1 || c.ServiceTier != "default" || c.Usage.InputTokens != 7552 {
			t.Errorf("%+v, %v", ev, err)
		}
		return
	}
	t.Error("no response.completed in the recording")
}

// Over the Chat API the usage comes in a chunk after the one that says the
// reply was cut: the error waits for it, however the stream ends.
func TestChatCutUsage(t *testing.T) {
	const cut = `data: {"id":"c","service_tier":"default","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}` + "\n\n"
	const usage = `data: {"id":"c","choices":[],"usage":{"prompt_tokens":31,"completion_tokens":200,"total_tokens":231}}` + "\n\n"
	for _, tt := range []struct {
		name, stream string
		broken       bool
		want         int
	}{
		{"usage, then [DONE]", cut + usage + "data: [DONE]\n\n", false, 231},
		{"no usage", cut + "data: [DONE]\n\n", false, 0},
		{"the stream ends there", cut, false, 0},
		{"the connection breaks there", cut, true, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tt.stream)
				w.(http.Flusher).Flush()
				if tt.broken {
					panic(http.ErrAbortHandler)
				}
			}))
			defer server.Close()
			c := &Client{BaseURL: server.URL, APIKey: "test-key"}
			s, err := c.ChatStream(context.Background(), ChatRequest{Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			for err == nil {
				_, err = s.Recv()
			}
			var se *StreamError
			if !errors.As(err, &se) || se.Code != "length" {
				t.Fatalf("error %v, want the server's word that it stopped at a limit", err)
			}
			if se.Usage.Total() != tt.want {
				t.Errorf("usage %+v, want %d in all", se.Usage, tt.want)
			}
		})
	}
}
