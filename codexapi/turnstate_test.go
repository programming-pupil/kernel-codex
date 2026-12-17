package codexapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// TestTurnState: a request of a turn with no token sends none; the token
// of a 200 OK is kept and goes back with each request after it; a later
// one, another reply's, replaces nothing; a refused request's is not
// taken; a turn of its own starts with none. Create and Stream alike.
// Lesson 30.
func TestTurnState(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get(TurnStateHeader))
		n := len(sent)
		if n == 1 {
			w.Header().Set(TurnStateHeader, "ts-refused")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"slow down","type":"rate_limit_exceeded"}}`))
			return
		}
		w.Header().Set(TurnStateHeader, map[int]string{2: "ts-1", 3: "ts-2", 4: "ts-3", 5: "ts-4"}[n])
		if r.Header.Get("Accept") == "text/event-stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","status":"completed","output":[]}`))
	}))
	t.Cleanup(srv.Close)

	c := &Client{BaseURL: srv.URL, APIKey: "test-key"}
	turn := &TurnState{}
	req := ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("hi")}, TurnState: turn}
	if _, err := c.Create(context.Background(), req); err == nil {
		t.Fatal("the 429 came back as no error")
	}
	if _, err := c.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	s, err := c.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := c.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if turn.Token() != "ts-1" {
		t.Errorf("the turn kept %q, want ts-1", turn.Token())
	}
	req.TurnState = &TurnState{} // the next turn
	if _, err := c.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if want := []string{"", "", "ts-1", "ts-1", ""}; !reflect.DeepEqual(sent, want) {
		t.Errorf("sent %q, want %q", sent, want)
	}
}
