package codexapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/websocket"
)

// Lesson 34. ListModels is a GET of /models, next to /responses, with
// client_version on the address and the provider's query parameters
// kept; the key goes as for a request for the model; the body comes back
// as it is, with the reply's ETag. No If-None-Match goes, as in Codex.
func TestListModels(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test-key", Query: url.Values{"api-version": {"2026-01-01"}}}
	reply, err := c.ListModels(context.Background(), "", "0.172.0")
	if err != nil {
		t.Fatal(err)
	}
	if string(reply.Body) != `{"models":[]}` || reply.ETag != `"v1"` {
		t.Fatalf("reply = %q, etag %q", reply.Body, reply.ETag)
	}
	if got.Method != http.MethodGet || got.URL.Path != "/v1/models" {
		t.Fatalf("%s %s, want GET /v1/models", got.Method, got.URL.Path)
	}
	q := got.URL.Query()
	if q.Get("client_version") != "0.172.0" || q.Get("api-version") != "2026-01-01" {
		t.Fatalf("query %v", q)
	}
	if got.Header.Get("Authorization") != "Bearer test-key" {
		t.Fatalf("Authorization %q", got.Header.Get("Authorization"))
	}
	for _, h := range []string{"If-None-Match", "Content-Type"} {
		if v := got.Header.Get(h); v != "" {
			t.Errorf("%s: %q, want none", h, v)
		}
	}
}

// A catalog of its own address (model_catalog_url): its query stays, the
// provider's and client_version go on it; an error is an *APIError with
// the status; a redirect is not followed.
func TestListModelsAt(t *testing.T) {
	var got *url.URL
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL
		switch r.URL.Path {
		case "/denied":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"no catalog for you","type":"invalid_request_error"}}`))
		case "/moved":
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		default:
			_, _ = w.Write([]byte(`{"models":[]}`))
		}
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: "http://unused.test/v1", Query: url.Values{"tenant": {"a"}}}
	if _, err := c.ListModels(context.Background(), srv.URL+"/catalog/v2?team=x", "0.172.0"); err != nil {
		t.Fatal(err)
	}
	if got.Path != "/catalog/v2" || got.Query().Get("team") != "x" || got.Query().Get("tenant") != "a" ||
		got.Query().Get("client_version") != "0.172.0" {
		t.Fatalf("got %s", got)
	}
	_, err := c.ListModels(context.Background(), srv.URL+"/denied", "0.172.0")
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusForbidden || ae.Message != "no catalog for you" {
		t.Fatalf("err = %#v", err)
	}
	_, err = c.ListModels(context.Background(), srv.URL+"/moved", "0.172.0")
	if !errors.As(err, &ae) || ae.StatusCode != http.StatusFound || got.Path != "/moved" {
		t.Fatalf("err = %v, last path %s", err, got.Path)
	}
	if _, err := c.ListModels(context.Background(), "catalog.json", "0.172.0"); err == nil ||
		!strings.Contains(err.Error(), "not an absolute URL") {
		t.Fatalf("a relative address: %v", err)
	}
}

// A reply to a request for the model that carries X-Models-Etag hands it
// out first, before its own events; a reply that carries none, nothing
// more than before.
func TestModelsETagOverHTTP(t *testing.T) {
	etag := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if etag != "" {
			w.Header().Set(ModelsETagHeader, etag)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\n"))
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL}
	events := func() []Event {
		s, err := c.Stream(context.Background(), ResponsesRequest{Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		var evs []Event
		for {
			ev, err := s.Recv()
			if err != nil {
				return evs
			}
			evs = append(evs, ev)
		}
	}
	if evs := events(); len(evs) != 1 {
		t.Fatalf("no ETag: %v", evs)
	}
	etag = `"v2"`
	evs := events()
	if len(evs) != 2 || evs[0] != (ModelsETag{ETag: `"v2"`}) {
		t.Fatalf("got %v", evs)
	}
	if _, ok := evs[1].(Completed); !ok {
		t.Fatalf("then %T", evs[1])
	}
}

// Over a WebSocket the ETag comes in codex.response.metadata, Codex's
// event for it; response.metadata, the turn's token's, is not where it
// is read.
func TestModelsETagOverWebsocket(t *testing.T) {
	d := &wsDecoder{}
	evs, err := d.next(`{"type":"codex.response.metadata","headers":{"x-models-etag":"v3"}}`)
	if err != nil || len(evs) != 1 || evs[0] != (ModelsETag{ETag: "v3"}) {
		t.Fatalf("got %v, %v", evs, err)
	}
	if evs, err := d.next(`{"type":"response.metadata","headers":{"X-Models-Etag":"v4"}}`); evs != nil || err != nil {
		t.Fatalf("response.metadata: %v, %v", evs, err)
	}

	c := wsServer(t, func(c *websocket.Conn) {
		_ = c.WriteText([]byte(`{"type":"codex.response.metadata","headers":{"x-models-etag":"v5"}}`))
		_ = c.WriteText([]byte(`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[]}}`))
	})
	sock, err := c.Connect(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	s, err := sock.Stream(context.Background(), ResponsesRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ev, err := s.Recv()
	if err != nil || ev != (ModelsETag{ETag: "v5"}) {
		t.Fatalf("first event %v, %v", ev, err)
	}
}
