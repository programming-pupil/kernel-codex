package model

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

func TestClassify(t *testing.T) {
	at := time.Now().Add(3 * time.Second)
	status := func(code int, errCode string, retryAt time.Time) error {
		return &codexapi.APIError{StatusCode: code, Code: errCode, Message: "…", RetryAt: retryAt}
	}
	stream := func(event, code string, retryAt time.Time) error {
		return &codexapi.StreamError{Event: event, Code: code, Message: "…", RetryAt: retryAt}
	}
	tests := []struct {
		name string
		err  error
		want Verdict
	}{
		// Sending again cannot help.
		{"400 bad request", status(400, "invalid_value", time.Time{}), Verdict{}},
		{"401 wrong key", status(401, "invalid_api_key", time.Time{}), Verdict{}},
		{"404 no such model", status(404, "model_not_found", time.Time{}), Verdict{}},
		{"429 no quota left", status(429, "insufficient_quota", at), Verdict{}},
		{"429 no credit left", status(429, "credit_balance_exhausted", time.Time{}), Verdict{}},
		{"400 too long", status(400, "context_length_exceeded", time.Time{}), Verdict{}},
		{"failed: too long", stream("response.failed", "context_length_exceeded", time.Time{}), Verdict{}},
		{"failed: no quota left", stream("response.failed", "insufficient_quota", time.Time{}), Verdict{}},
		{"incomplete: max_output_tokens", stream("response.incomplete", "max_output_tokens", time.Time{}), Verdict{}},
		{"429, a type and no code", &codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", RetryAt: at}, Verdict{}},
		{"429 OpenAI's own limit", status(429, "organization_usage_limit_exceeded", at), Verdict{}},
		{"failed: billing not active", stream("response.failed", "billing_not_active", time.Time{}), Verdict{}},
		{"503, x-should-retry: false", &codexapi.APIError{StatusCode: 503, NoRetry: true, RetryAt: at}, Verdict{}},
		{"429 larger than the limit", &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Limit 30000, Requested 45000.", RetryAt: at}, Verdict{}},
		{"stopped", fmt.Errorf("Post …: %w", context.Canceled), Verdict{}},

		// Only when the server says when.
		{"429 rate limit, Retry-After", status(429, "rate_limit_exceeded", at), Verdict{Again, at}},
		{"429 rate limit, no Retry-After", status(429, "rate_limit_exceeded", time.Time{}), Verdict{}},
		{"503 overloaded, Retry-After", status(503, "server_is_overloaded", at), Verdict{Again, at}},
		{"503 overloaded, no Retry-After", status(503, "server_is_overloaded", time.Time{}), Verdict{}},
		{"failed: overloaded, no advice", stream("response.failed", "server_is_overloaded", time.Time{}), Verdict{}},

		// The trouble may pass.
		{"500", status(500, "server_error", time.Time{}), Verdict{Retry: Again}},
		{"502, Retry-After", status(502, "", at), Verdict{Again, at}},
		{"failed: rate limit, the message names the wait", stream("response.failed", "rate_limit_exceeded", at), Verdict{Again, at}},
		{"failed: rate limit, no advice", stream("response.failed", "rate_limit_exceeded", time.Time{}), Verdict{Retry: Again}},
		{"failed: server error", stream("response.failed", "server_error", time.Time{}), Verdict{Retry: Again}},
		{"error event, a code never seen", stream("error", "brand_new_code", time.Time{}), Verdict{Retry: Again}},
		{"stream cut short", ErrStreamClosed, Verdict{Retry: Again}},
		{"stream gone quiet", codexapi.ErrIdleTimeout, Verdict{Retry: Again}},
		{"connection dropped", fmt.Errorf("Post %q: %w", "…/responses", io.EOF), Verdict{Retry: Again}},
		{"read cut off", io.ErrUnexpectedEOF, Verdict{Retry: Again}},

		// Not reached at all.
		{"name does not resolve", &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "api.example"}}, Verdict{Retry: Offline}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.err); got != tt.want {
				t.Errorf("Classify(%v) = %+v, want %+v", tt.err, got, tt.want)
			}
		})
	}
}

// Real errors from the network: nothing listening at the address is
// Offline; a server that answers and then hangs up is not.
func TestClassifyNetwork(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens there now

	hangUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close() // takes the request, closes the connection, answers nothing
		}
	}))
	defer hangUp.Close()

	for _, tt := range []struct {
		url  string
		want Retry
	}{
		{"http://" + addr + "/v1/responses", Offline},
		{hangUp.URL + "/v1/responses", Again},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, tt.url, nil)
		resp, err := http.DefaultClient.Do(req)
		cancel()
		if err == nil {
			resp.Body.Close()
			t.Fatalf("POST %s: no error", tt.url)
		}
		if got := Classify(err).Retry; got != tt.want {
			t.Errorf("Classify(%v) = %v, want %v", err, got, tt.want)
		}
	}
}

// TestClassifyUntrusted: a server whose certificate is not one trusted
// is Fatal: asked again, it shows the same certificate. Lesson 29.
func TestClassifyUntrusted(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	defer srv.Close()
	resp, err := http.DefaultClient.Post(srv.URL+"/v1/responses", "application/json", nil)
	if err == nil {
		resp.Body.Close()
		t.Fatal("httptest's certificate was trusted")
	}
	if got := Classify(err); got != (Verdict{}) {
		t.Errorf("Classify(%v) = %+v, want Fatal", err, got)
	}
}

// TestClassifyProxy: through a proxy that does not answer, the server
// cannot be reached: Offline, as without one. A proxy that answers 407
// was reached: Again. Lesson 29.
func TestClassifyProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	down := ln.Addr().String()
	ln.Close() // nothing listens there now
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "", http.StatusProxyAuthRequired)
	}))
	defer auth.Close()

	for _, tt := range []struct {
		proxy string
		want  Retry
	}{
		{"http://" + down, Offline},
		{auth.URL, Again},
	} {
		proxy, _ := url.Parse(tt.proxy)
		c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
		resp, err := c.Post("https://api.example.test/v1/responses", "application/json", nil)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("through %s: no error", tt.proxy)
		}
		if got := Classify(err).Retry; got != tt.want {
			t.Errorf("Classify(%v) = %v, want %v", err, got, tt.want)
		}
	}
}
