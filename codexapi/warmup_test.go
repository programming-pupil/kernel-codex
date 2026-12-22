package codexapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Lesson 33. A warmup goes as the same message with "generate": false at
// the end; a request that is no warmup has no "generate" at all: the
// server's default, true.
func TestWarmupMessage(t *testing.T) {
	req := ResponsesRequest{Model: "m", Input: []Item{DeveloperMessage("rules")}, Warmup: true}
	got, err := req.createMessage()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(got), `"store":false,"generate":false}`) {
		t.Fatalf("warmup: %s", got)
	}
	req.Warmup = false
	got, err = req.createMessage()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "generate") {
		t.Fatalf("not a warmup: %s", got)
	}
}

// Over HTTP a warmup is refused before anything is sent: the documented
// "generate": false is the WebSocket's, and a POST would get a reply.
func TestWarmupOverHTTP(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		http.Error(w, "no", http.StatusTeapot)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "test"}
	_, err := c.Stream(context.Background(), ResponsesRequest{Model: "m", Warmup: true})
	if !errors.Is(err, ErrWarmupOverHTTP) {
		t.Fatalf("err = %v, want ErrWarmupOverHTTP", err)
	}
	if n := posts.Load(); n != 0 {
		t.Fatalf("%d POSTs went out", n)
	}
}
