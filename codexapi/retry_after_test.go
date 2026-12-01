package codexapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		value string
		want  time.Time
		ok    bool
	}{
		{"1", now.Add(time.Second), true},
		{" 120 ", now.Add(2 * time.Minute), true},
		{"0", now, true},
		{"Tue, 01 Dec 2026 08:00:30 GMT", now.Add(30 * time.Second), true},
		{"Tue, 01 Dec 2026 07:59:00 GMT", now, true}, // already past: now
		{"1.5", time.Time{}, false},                  // seconds are whole
		{"-1", time.Time{}, false},
		{"bad", time.Time{}, false},
		{"", time.Time{}, false},
		{"99999999999999999999", time.Time{}, false},
	}
	for _, tt := range tests {
		got, ok := ParseRetryAfter(tt.value, now)
		if !got.Equal(tt.want) || ok != tt.ok {
			t.Errorf("ParseRetryAfter(%q) = %v, %v; want %v, %v", tt.value, got, ok, tt.want, tt.ok)
		}
	}
}

// An error inside a stream says when to try again the way Codex reads it
// (codex-api/src/sse/responses_error.rs and its tests): a Retry-After among
// the error's headers first; then, for a rate limit only, its message.
func TestStreamErrorRetryAt(t *testing.T) {
	failed := func(code, message, header string) string {
		headers := ""
		if header != "" {
			headers = fmt.Sprintf(`,"headers":{"Retry-After":%q}`, header)
		}
		return fmt.Sprintf(`{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":%q,"message":%q%s}}}`,
			code, message, headers)
	}
	tests := []struct {
		name string
		data string
		wait time.Duration // 0: no advice
	}{
		{"rate limit: the message names the wait",
			failed("rate_limit_exceeded", "Rate limit reached for gpt-6-luna on tokens per min (TPM): Limit 30000, Used 22999, Requested 12528. Please try again in 11.054s. Visit the rate limits page to learn more.", ""),
			11054 * time.Millisecond},
		{"rate limit in seconds", failed("rate_limit_exceeded", "Rate limit exceeded. Try again in 1 second.", ""), time.Second},
		{"slow_down in milliseconds", failed("slow_down", "Please try again in 500ms.", ""), 500 * time.Millisecond},
		{"a header beats the message", failed("rate_limit_exceeded", "Rate limit exceeded. Try again in 4 seconds.", "1"), time.Second},
		{"a header that does not parse: the message", failed("rate_limit_exceeded", "Try again in 1 second.", "bad"), time.Second},
		{"overloaded, with a header", failed("server_is_overloaded", "This model is overloaded.", "2"), 2 * time.Second},
		{"overloaded, no header", failed("server_is_overloaded", "This model is overloaded.", ""), 0},
		{"not a rate limit: the message is not read", failed("server_error", "Please try again in 1s.", ""), 0},
		{"error event, headers at the top",
			`{"type":"error","code":"server_is_overloaded","message":"Try again later.","headers":{"retry-after":"3"}}`,
			3 * time.Second},
		{"error event, nested, a number",
			`{"type":"error","error":{"code":"rate_limit_exceeded","message":"Rate limit reached.","headers":{"Retry-After":2}}}`,
			2 * time.Second},
		{"error event, rate limit, no advice",
			`{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached.","sequence_number":3}`,
			0},
		{"incomplete: no advice",
			`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`,
			0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := time.Now()
			_, err := decodeEvent(tt.data)
			after := time.Now()
			var se *StreamError
			if !errors.As(err, &se) {
				t.Fatalf("err = %v, want a *StreamError", err)
			}
			if tt.wait == 0 {
				if !se.RetryAt.IsZero() {
					t.Errorf("RetryAt = %v, want zero", se.RetryAt)
				}
				return
			}
			if se.RetryAt.Before(before.Add(tt.wait)) || se.RetryAt.After(after.Add(tt.wait)) {
				t.Errorf("RetryAt is %v from now, want %v", se.RetryAt.Sub(before), tt.wait)
			}
		})
	}
}

// Over HTTP only the Retry-After header says when: the body of a 429 is
// not read for it, as with Codex.
func TestAPIErrorRetryAt(t *testing.T) {
	tests := []struct {
		name   string
		header string
		wait   time.Duration
	}{
		{"Retry-After in seconds", "2", 2 * time.Second},
		{"no header: the message is not read", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.header != "" {
					w.Header().Set("Retry-After", tt.header)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				fmt.Fprint(w, `{"error":{"message":"Rate limit reached for requests. Please try again in 6s.","type":"requests","code":"rate_limit_exceeded"}}`)
			}))
			defer srv.Close()
			c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test"}
			for _, call := range []func() error{
				func() error { _, err := c.Create(context.Background(), ResponsesRequest{Model: "m"}); return err },
				func() error { _, err := c.Stream(context.Background(), ResponsesRequest{Model: "m"}); return err },
			} {
				before := time.Now()
				err := call()
				after := time.Now()
				var ae *APIError
				if !errors.As(err, &ae) || ae.StatusCode != 429 || ae.Code != "rate_limit_exceeded" {
					t.Fatalf("err = %v, want an HTTP 429 *APIError", err)
				}
				if tt.wait == 0 {
					if !ae.RetryAt.IsZero() {
						t.Errorf("RetryAt = %v, want zero", ae.RetryAt)
					}
					continue
				}
				if ae.RetryAt.Before(before.Add(tt.wait)) || ae.RetryAt.After(after.Add(tt.wait)) {
					t.Errorf("RetryAt is %v from now, want %v", ae.RetryAt.Sub(before), tt.wait)
				}
			}
		})
	}
}
