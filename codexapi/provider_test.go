package codexapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// sent starts a server that records the request it gets and refuses it,
// so that Create and Stream come back at once; it returns the base URL,
// under /openai, and the request.
func sent(t *testing.T) (string, func() *http.Request) {
	t.Helper()
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte(`{"error":{"message":"recorded","type":"test"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/openai", func() *http.Request { return got }
}

// TestProviderRequest: a provider's query parameters go on the address,
// after /responses; its headers go along; the client's own headers win
// over a provider's of the same name, Authorization too when there is a
// key. Create and Stream build the request the same way. Lesson 26.
func TestProviderRequest(t *testing.T) {
	req := ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("hi")}}
	for _, stream := range []bool{false, true} {
		base, got := sent(t)
		header := http.Header{"X-Team": {"course"}, "Authorization": {"Bearer from-header"},
			"Content-Type": {"text/plain"}, "X-Empty": {}}
		c := &Client{BaseURL: base + "/", APIKey: "test-key-1",
			Query: url.Values{"api-version": {"2025-04-01-preview"}}, Header: header}
		var err error
		if stream {
			_, err = c.Stream(context.Background(), req)
		} else {
			_, err = c.Create(context.Background(), req)
		}
		if ae := (*APIError)(nil); !errors.As(err, &ae) || ae.StatusCode != http.StatusTeapot {
			t.Fatalf("stream %t: %v, want the server's 418", stream, err)
		}
		r := got()
		if r.URL.Path != "/openai/responses" || r.URL.RawQuery != "api-version=2025-04-01-preview" {
			t.Errorf("stream %t: sent to %s", stream, r.URL)
		}
		for name, want := range map[string]string{"X-Team": "course", "Authorization": "Bearer test-key-1",
			"Content-Type": "application/json"} {
			if v := r.Header.Get(name); v != want {
				t.Errorf("stream %t: %s: %q, want %q", stream, name, v, want)
			}
		}
		if _, ok := r.Header["X-Empty"]; ok {
			t.Errorf("stream %t: a header with no value went out", stream)
		}
		if stream != (r.Header.Get("Accept") == "text/event-stream") {
			t.Errorf("stream %t: Accept %q", stream, r.Header.Get("Accept"))
		}
		if header.Get("Authorization") != "Bearer from-header" || header.Get("Content-Type") != "text/plain" {
			t.Errorf("stream %t: the client changed the provider's headers: %v", stream, header)
		}
	}
}

// TestNoKeyNoAuthorization: a client with no key sends no Authorization:
// an Ollama on this machine takes none, and the key of another provider
// must not go there. A provider's own Authorization header, if any, goes
// as it is. Lesson 26.
func TestNoKeyNoAuthorization(t *testing.T) {
	req := ResponsesRequest{Model: "gpt-oss:20b", Input: []Item{UserMessage("hi")}}
	base, got := sent(t)
	_, _ = (&Client{BaseURL: base}).Stream(context.Background(), req)
	if v, ok := got().Header["Authorization"]; ok {
		t.Errorf("no key, and Authorization %q went out", v)
	}
	base, got = sent(t)
	_, _ = (&Client{BaseURL: base, Header: http.Header{"Authorization": {"Bearer gw-1"}}}).Stream(context.Background(), req)
	if v := got().Header.Get("Authorization"); v != "Bearer gw-1" {
		t.Errorf("Authorization %q, want the provider's own", v)
	}
}
