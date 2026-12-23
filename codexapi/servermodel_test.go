package codexapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/websocket"
)

// Lesson 36: where the server says which model wrote the reply.

// Over HTTP, in the 200 OK's headers: ServerModel first, before the
// catalog's ETag and the reply's own events, as Codex hands them out.
func TestServerModelFromHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("openai-model", "gpt-5.6-luna") // any letter case
		w.Header().Set(ModelsETagHeader, "v2")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\n"))
	}))
	t.Cleanup(srv.Close)
	s, err := (&Client{BaseURL: srv.URL}).Stream(context.Background(), ResponsesRequest{Model: "gpt-6-luna"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	evs, _ := recvAll(s)
	if len(evs) != 3 || evs[0] != (ServerModel{Model: "gpt-5.6-luna"}) || evs[1] != (ModelsETag{ETag: "v2"}) {
		t.Fatalf("got %v", evs)
	}
	if _, ok := evs[2].(Completed); !ok {
		t.Fatalf("then %T", evs[2])
	}
}

// In an event: response.headers first, then the event's own headers; the
// name in any letter case, x-openai-model too; the value a string or a
// list. The event itself comes right after.
func TestServerModelInEvents(t *testing.T) {
	tests := []struct {
		name, data, want string
		then             bool // the event itself is one the engine reads
	}{
		{"response.headers", `{"type":"response.created","response":{"id":"r","headers":{"OpenAI-Model":"gpt-5.6-luna"}}}`, "gpt-5.6-luna", true},
		{"event headers", `{"type":"response.metadata","headers":{"openai-model":"gpt-5.6-luna"}}`, "gpt-5.6-luna", false},
		{"x-openai-model", `{"type":"response.metadata","headers":{"X-OpenAI-Model":"gpt-5.6-luna"}}`, "gpt-5.6-luna", false},
		{"a list", `{"type":"response.metadata","headers":{"openai-model":["gpt-5.6-luna","other"]}}`, "gpt-5.6-luna", false},
		{"response.headers first", `{"type":"response.created","response":{"id":"r","headers":{"openai-model":"a"}},"headers":{"openai-model":"b"}}`, "a", true},
		{"none", `{"type":"response.created","response":{"id":"r","model":"gpt-6-luna"}}`, "", true},
		{"not a string", `{"type":"response.metadata","headers":{"openai-model":7}}`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evs, err := responsesDecoder{}.next(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			var want []Event
			if tt.want != "" {
				want = append(want, ServerModel{Model: tt.want})
			}
			if tt.then {
				want = append(want, Created{ResponseID: "r"})
			}
			if !slices.Equal(evs, want) {
				t.Fatalf("got %v, want %v", evs, want)
			}
		})
	}
}

// Over a WebSocket: the handshake's model comes first in every reply over
// the connection, and a response.metadata event's headers are read as
// over SSE. The turn's token in the same event is still kept.
func TestServerModelOverWebsocket(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, http.Header{"Openai-Model": {"gpt-6-luna"}})
		if err != nil {
			return
		}
		defer c.Close(websocket.CloseNormal, "")
		for i := range 2 {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
			if i == 1 {
				_ = c.WriteText([]byte(`{"type":"response.metadata","headers":{"openai-model":"gpt-5.6-luna","x-codex-turn-state":"ts"}}`))
			}
			_ = c.WriteText([]byte(`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`))
		}
		_, _, _ = c.ReadMessage()
	}))
	t.Cleanup(srv.Close)
	sock, err := (&Client{BaseURL: srv.URL, IdleTimeout: 2 * time.Second}).Connect(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	var ts TurnState
	for i, want := range [][]string{{"gpt-6-luna"}, {"gpt-6-luna", "gpt-5.6-luna"}} {
		s, err := sock.Stream(context.Background(), ResponsesRequest{Model: "gpt-6-luna", TurnState: &ts})
		if err != nil {
			t.Fatal(err)
		}
		evs, _ := recvAll(s)
		s.Close()
		var got []string
		for _, ev := range evs {
			if m, ok := ev.(ServerModel); ok {
				got = append(got, m.Model)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("reply %d: server models %q, want %q", i+1, got, want)
		}
	}
	if ts.Token() != "ts" {
		t.Errorf("turn state %q, want it kept", ts.Token())
	}
}
