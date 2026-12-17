package codexapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// TestRequestMetadata: the request's own headers go out over the
// provider's of the same name, the others of the provider's stay, and
// client_metadata is in the body. Lesson 30.
func TestRequestMetadata(t *testing.T) {
	var got http.Header
	var body struct {
		ClientMetadata map[string]string `json:"client_metadata"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","status":"completed","output":[]}`))
	}))
	t.Cleanup(srv.Close)

	c := &Client{BaseURL: srv.URL, APIKey: "test-key", Header: http.Header{
		"Session-Id": {"from-the-provider"},
		"X-Team":     {"kernel"},
	}}
	req := ResponsesRequest{
		Model:          "gpt-6-luna",
		Input:          []Item{UserMessage("hi")},
		ClientMetadata: map[string]string{"session_id": "s-1", "turn_id": "1"},
		Header:         http.Header{"Session-Id": {"s-1"}, "Thread-Id": {"s-1"}},
	}
	if _, err := c.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got.Values(SessionIDHeader)[0] != "s-1" || len(got.Values(SessionIDHeader)) != 1 ||
		got.Get(ThreadIDHeader) != "s-1" || got.Get("X-Team") != "kernel" {
		t.Errorf("headers: %v", got)
	}
	if got.Get(ClientRequestIDHeader) != "" {
		t.Errorf("a client without RequestID named the request %q", got.Get(ClientRequestIDHeader))
	}
	if !reflect.DeepEqual(body.ClientMetadata, req.ClientMetadata) {
		t.Errorf("client_metadata: %v", body.ClientMetadata)
	}
}

// TestRequestIDEachTime: every HTTP request gets a name of its own, the
// one sent again after a 401 too; rotating's Token is always the old one.
// Lesson 30.
func TestRequestIDEachTime(t *testing.T) {
	var ids []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ids = append(ids, r.Header.Get(ClientRequestIDHeader))
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer test-token-2" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"expired","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"resp_1","status":"completed","output":[]}`))
	}))
	t.Cleanup(srv.Close)

	n := 0
	c := &Client{BaseURL: srv.URL, Auth: &rotating{}, RequestID: func() string {
		n++
		return fmt.Sprintf("req-%d", n)
	}}
	req := ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("hi")}}
	if _, err := c.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// Each Create: the old token, a 401, the new token.
	if want := []string{"req-1", "req-2", "req-3", "req-4"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("request ids %q, want %q", ids, want)
	}
}
