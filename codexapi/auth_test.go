package codexapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// rotating are Credentials with a token that the server stops taking: Token
// is the old one, Refresh the new.
type rotating struct{ refreshed []string }

func (*rotating) Token(context.Context) (string, error) { return "test-token-1", nil }

func (r *rotating) Refresh(_ context.Context, rejected string) (string, error) {
	r.refreshed = append(r.refreshed, rejected)
	return "test-token-2", nil
}

// TestCreateRefreshAfter401: Create, too, tries once more after a 401,
// with the new token; the trace says so, and shows no token. Lesson 27.
func TestCreateRefreshAfter401(t *testing.T) {
	var sentWith []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sentWith = append(sentWith, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer test-token-2" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: test-token-1.","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"resp_1","status":"completed","output":[]}`))
	}))
	t.Cleanup(srv.Close)

	var trace strings.Builder
	auth := &rotating{}
	c := &Client{BaseURL: srv.URL, Auth: auth, Trace: &trace}
	if _, err := c.Create(context.Background(), ResponsesRequest{Model: "gpt-6-luna", Input: []Item{UserMessage("hi")}}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(sentWith, ",") != "Bearer test-token-1,Bearer test-token-2" || len(auth.refreshed) != 1 {
		t.Errorf("sent with %q, refreshed for %q", sentWith, auth.refreshed)
	}
	if !strings.Contains(trace.String(), "→ POST /responses  (again, with a new token)") ||
		strings.Contains(trace.String(), "Bearer") {
		t.Errorf("trace:\n%s", trace.String())
	}
}
