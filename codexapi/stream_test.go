package codexapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// sse writes events the way the server does: an "event:" line with the
// type, a "data:" line with the JSON, a blank line. Codex's tests have the
// same helper (sse in core/tests/common/responses.rs).
func sse(events ...string) string {
	var b strings.Builder
	for _, data := range events {
		var e struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(data), &e)
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", e.Type, data)
	}
	return b.String()
}

const (
	evCreated   = `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`
	evProgress  = `{"type":"response.in_progress","response":{"id":"resp_1","status":"in_progress"}}`
	evAdded     = `{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","phase":"final_answer","content":[]}}`
	evDelta1    = `{"type":"response.output_text.delta","item_id":"msg_1","delta":"不会"}`
	evDelta2    = `{"type":"response.output_text.delta","item_id":"msg_1","delta":"。"}`
	evDone      = `{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"不会。","annotations":[]}]}}`
	evCompleted = `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":20,"output_tokens":3,"total_tokens":23}}}`
)

// streamServer answers every request with 200 OK and calls write, which
// sends the events and may then hold the connection open. Each part is
// flushed at once, so the client gets it while the handler goes on.
// Holding stops when the client goes away or the test ends.
func streamServer(t *testing.T, write func(send func(string), hold func())) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		send := func(s string) {
			_, _ = io.WriteString(w, s)
			w.(http.Flusher).Flush()
		}
		hold := func() {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}
		write(send, hold)
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	return srv
}

func recvAll(s *EventStream) ([]Event, error) {
	var events []Event
	for {
		ev, err := s.Recv()
		if err != nil {
			return events, err
		}
		events = append(events, ev)
	}
}

// kinds names the events, to compare sequences.
func kinds(events []Event) string {
	var names []string
	for _, ev := range events {
		names = append(names, strings.TrimPrefix(fmt.Sprintf("%T", ev), "codexapi."))
	}
	return strings.Join(names, " ")
}

func TestStream(t *testing.T) {
	var body map[string]any
	var accept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		accept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse(evCreated, evProgress, evAdded, evDelta1, evDelta2, evDone, evCompleted))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}
	s, err := c.Stream(context.Background(), ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("降到 1.21 会怎样？")}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	events, err := recvAll(s)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF after Completed", err)
	}
	// in_progress is not needed, so it is skipped.
	want := "Created OutputItemAdded OutputTextDelta OutputTextDelta OutputItemDone Completed"
	if got := kinds(events); got != want {
		t.Errorf("events:\n got %s\nwant %s", got, want)
	}
	if body["stream"] != true || body["store"] != false || accept != "text/event-stream" {
		t.Errorf("request: stream %v, store %v, Accept %q", body["stream"], body["store"], accept)
	}
	if d := events[2].(OutputTextDelta); d.ItemID != "msg_1" || d.Delta != "不会" {
		t.Errorf("first delta = %+v", d)
	}
}

// After Completed the reply is whole: Recv stops, even though the server
// keeps the connection open. Codex has the same test
// (emits_completed_without_stream_end).
func TestStreamStopsAtCompleted(t *testing.T) {
	srv := streamServer(t, func(send func(string), hold func()) {
		send(sse(evCreated, evDone, evCompleted))
		hold()
	})
	s, err := (&Client{BaseURL: srv.URL, IdleTimeout: 5 * time.Second}).Stream(context.Background(), ResponsesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	events, err := recvAll(s)
	if !errors.Is(err, io.EOF) || kinds(events) != "Created OutputItemDone Completed" {
		t.Errorf("got %s, %v", kinds(events), err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Recv waited %v after Completed", d)
	}
}

// A stream that ends before Completed ends with io.EOF too; the events so
// far are no reply (model.Collect reports ErrStreamClosed).
func TestStreamCutShort(t *testing.T) {
	srv := streamServer(t, func(send func(string), hold func()) {
		send(sse(evCreated, evAdded, evDelta1))
		send("event: response.output_text.delta\ndata: {\"type\":\"respon") // half an event, then gone
	})
	s, err := (&Client{BaseURL: srv.URL}).Stream(context.Background(), ResponsesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	events, err := recvAll(s)
	if !errors.Is(err, io.EOF) || kinds(events) != "Created OutputItemAdded OutputTextDelta" {
		t.Errorf("got %s, %v; want three events, then io.EOF", kinds(events), err)
	}
}

// A stream that goes quiet, the connection still open, is stuck. The
// clock runs between two events, not over the whole reply.
func TestStreamIdleTimeout(t *testing.T) {
	const idle = 200 * time.Millisecond
	t.Run("between events", func(t *testing.T) {
		srv := streamServer(t, func(send func(string), hold func()) {
			for _, ev := range []string{evCreated, evAdded, evDelta1} {
				send(sse(ev))
				time.Sleep(idle / 2) // slow, but never quiet for long
			}
			hold()
		})
		s, err := (&Client{BaseURL: srv.URL, IdleTimeout: idle}).Stream(context.Background(), ResponsesRequest{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		start := time.Now()
		events, err := recvAll(s)
		if !errors.Is(err, ErrIdleTimeout) || len(events) != 3 {
			t.Fatalf("got %s, %v; want three events, then ErrIdleTimeout", kinds(events), err)
		}
		if err.Error() != "idle timeout waiting for SSE" {
			t.Errorf("error = %q", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("gave up after %v", d)
		}
	})
	t.Run("before the headers", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer srv.Close()
		defer close(release)
		_, err := (&Client{BaseURL: srv.URL, IdleTimeout: idle}).Stream(context.Background(), ResponsesRequest{})
		if !errors.Is(err, ErrIdleTimeout) {
			t.Errorf("err = %v, want ErrIdleTimeout", err)
		}
	})
}

// The status was 200 OK; the error comes in the stream.
func TestStreamErrorEvents(t *testing.T) {
	tests := []struct {
		name, event, want string
	}{
		{"failed", `{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"server_error","message":"The server had an error."}}}`,
			"response.failed server_error: The server had an error."},
		{"error", `{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached.","param":null}`,
			"error rate_limit_exceeded: Rate limit reached."},
		{"incomplete", `{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`,
			"response.incomplete max_output_tokens: the reply stopped before it was finished"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := streamServer(t, func(send func(string), hold func()) {
				send(sse(evCreated, evAdded, evDelta1, tt.event))
			})
			s, err := (&Client{BaseURL: srv.URL}).Stream(context.Background(), ResponsesRequest{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			events, err := recvAll(s)
			var se *StreamError
			if !errors.As(err, &se) || err.Error() != tt.want || len(events) != 3 {
				t.Errorf("got %s, %v\nwant three events, then %q", kinds(events), err, tt.want)
			}
		})
	}
}

// A refused request has no stream at all: Stream returns the API's error.
func TestStreamHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached.","type":"requests","code":"rate_limit_exceeded"}}`))
	}))
	defer srv.Close()
	s, err := (&Client{BaseURL: srv.URL}).Stream(context.Background(), ResponsesRequest{})
	var apiErr *APIError
	if s != nil || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Errorf("got %v, %v; want a 429 APIError", s, err)
	}
}

// A server that ignores stream true sends the whole reply as JSON. It is
// read anyway and handed out as the events of a whole reply.
func TestStreamWholeJSON(t *testing.T) {
	reply, err := os.ReadFile("testdata/chat_reply1_commentary.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	}))
	defer srv.Close()
	s, err := (&Client{BaseURL: srv.URL}).Stream(context.Background(), ResponsesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	events, err := recvAll(s)
	want := "Created OutputItemDone OutputItemDone OutputItemDone OutputItemDone OutputItemDone Completed"
	if !errors.Is(err, io.EOF) || kinds(events) != want {
		t.Errorf("got %s, %v", kinds(events), err)
	}
}

func TestStreamNotEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>gateway login</html>")
	}))
	defer srv.Close()
	_, err := (&Client{BaseURL: srv.URL}).Stream(context.Background(), ResponsesRequest{})
	if err == nil || !strings.Contains(err.Error(), `"text/html"`) {
		t.Errorf("err = %v, want one naming text/html", err)
	}
}

// Trace gets the request and then the events exactly as they came.
func TestStreamTrace(t *testing.T) {
	raw := sse(evCreated, evDone, evCompleted)
	srv := streamServer(t, func(send func(string), hold func()) { send(raw) })
	var trace bytes.Buffer
	s, err := (&Client{BaseURL: srv.URL, APIKey: "test-key", Trace: &trace}).Stream(context.Background(), ResponsesRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recvAll(s); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	s.Close()
	got := trace.String()
	for _, want := range []string{"→ POST /responses", `"stream": true`, "← 200 OK\n" + raw} {
		if !strings.Contains(got, want) {
			t.Errorf("trace is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "test-key") {
		t.Error("trace shows the API key")
	}
}
