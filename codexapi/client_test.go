package codexapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// fakeServer stands in for the Responses API: it checks the request the way
// the real server would, then answers with a recorded reply.
func fakeServer(t *testing.T, status int, replyFile string) *httptest.Server {
	t.Helper()
	reply, err := os.ReadFile(replyFile)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			t.Errorf("got %s %s, want POST /v1/responses", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("body is not JSON: %v", err)
		}
		if req["store"] != false {
			t.Errorf(`"store" = %v, want false`, req["store"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(reply)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testRequest() ResponsesRequest {
	return ResponsesRequest{
		Model: "gpt-6-luna",
		Input: []Item{DeveloperMessage("回答一句话。"), UserMessage("Go 里怎么把字符串转成整数？")},
	}
}

func TestCreate(t *testing.T) {
	srv := fakeServer(t, http.StatusOK, "testdata/response.json")
	var trace bytes.Buffer
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test-key", Trace: &trace}

	resp, err := c.Create(context.Background(), testRequest())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resp.OutputText(), "用标准库 `strconv.Atoi`") {
		t.Errorf("OutputText() = %q", resp.OutputText())
	}
	// The trace shows both sides, and never the key.
	for _, want := range []string{"→ POST /responses", `"store": false`, "← 200 OK", `"type": "reasoning"`} {
		if !strings.Contains(trace.String(), want) {
			t.Errorf("trace is missing %q", want)
		}
	}
	if strings.Contains(trace.String(), "test-key") {
		t.Error("trace shows the API key")
	}
}

func TestCreateAPIError(t *testing.T) {
	srv := fakeServer(t, http.StatusUnauthorized, "testdata/error_401.json")
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}

	_, err := c.Create(context.Background(), testRequest())
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want an *APIError", err)
	}
	if apiErr.StatusCode != 401 || apiErr.Code != "invalid_api_key" || apiErr.Type != "invalid_request_error" {
		t.Errorf("APIError = %+v", apiErr)
	}
}

func TestCreateErrorNotJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "test-key"}

	_, err := c.Create(context.Background(), testRequest())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 502 || apiErr.Message != "bad gateway" {
		t.Errorf("err = %v, want HTTP 502 with the raw body as message", err)
	}
}

// TestAPIErrorNeitherCodeNorType: a body that is not the API's, a proxy's
// or a server's own page, says no kind: the status is followed by the
// colon, with no space before it. Lesson 29.
func TestAPIErrorNeitherCodeNorType(t *testing.T) {
	got := newAPIError(404, []byte("404 page not found\n")).Error()
	if want := "HTTP 404: 404 page not found"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// TestAPIErrorWithoutCode: a 400 about the input comes with "code": null;
// the message then names the type instead.
func TestAPIErrorWithoutCode(t *testing.T) {
	body := []byte(`{"error":{"message":"No tool output found for function call call_1.",` +
		`"type":"invalid_request_error","param":"input","code":null}}`)
	got := newAPIError(400, body).Error()
	want := "HTTP 400 invalid_request_error: No tool output found for function call call_1."
	if got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// TestRedirectNotFollowed: a request for the model follows no redirect,
// whichever client sends it; the error says where it pointed. Lesson 29.
func TestRedirectNotFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("followed the redirect to %s", r.URL.Path)
		}
		http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	for _, hc := range []*http.Client{nil, {}} {
		c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test-key", HTTP: hc}
		_, err := c.Create(context.Background(), testRequest())
		var apiErr *APIError
		want := "HTTP 307: redirected to " + srv.URL + "/login, not followed"
		if !errors.As(err, &apiErr) || err.Error() != want {
			t.Errorf("err = %v, want %s", err, want)
		}
		if _, err := c.Stream(context.Background(), testRequest()); err == nil || err.Error() != want {
			t.Errorf("Stream: err = %v, want %s", err, want)
		}
	}
}
