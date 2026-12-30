package codexapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestRefusedHeaders: what a refusal's headers say of trying again, and of
// whose limit it is; the finer wait goes before the coarser one, a wait that is
// none counts for nothing.
func TestRefusedHeaders(t *testing.T) {
	for _, c := range []struct {
		name   string
		header map[string]string
		wait   time.Duration // 0: not said
		stop   bool
	}{
		{"in milliseconds", map[string]string{"retry-after-ms": "1500", "Retry-After": "2"}, 1500 * time.Millisecond, false},
		{"milliseconds that are none", map[string]string{"retry-after-ms": "soon", "Retry-After": "2"}, 2 * time.Second, false},
		{"less than nothing", map[string]string{"retry-after-ms": "-5", "Retry-After": "2"}, 2 * time.Second, false},
		{"do not", map[string]string{"x-should-retry": "false", "Retry-After": "2"}, 2 * time.Second, true},
		{"do, which changes nothing", map[string]string{"x-should-retry": "true"}, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.Header().Set("x-codex-rate-limit-reached-type", "workspace_member_credits_depleted")
				w.WriteHeader(http.StatusTooManyRequests)
				fmt.Fprint(w, `{"error":{"message":"no","type":"usage_limit_reached","resets_at":1804675800,"limit_window_minutes":300}}`)
			}))
			defer srv.Close()
			before := time.Now()
			_, err := (&codexapi.Client{BaseURL: srv.URL, APIKey: "test"}).Create(context.Background(), codexapi.ResponsesRequest{Model: "m"})
			var ae *codexapi.APIError
			if !errors.As(err, &ae) {
				t.Fatal(err)
			}
			if ae.NoRetry != c.stop || ae.ResetsAt != 1804675800 || ae.WindowMinutes != 300 || ae.Reached != "workspace_member_credits_depleted" {
				t.Errorf("%+v", ae)
			}
			if c.wait == 0 != ae.RetryAt.IsZero() || c.wait != 0 && (ae.RetryAt.Before(before.Add(c.wait)) || ae.RetryAt.After(time.Now().Add(c.wait))) {
				t.Errorf("RetryAt is %v from the start, want %v", ae.RetryAt.Sub(before), c.wait)
			}
		})
	}
}

func TestOverLimit(t *testing.T) {
	for _, c := range []struct {
		message      string
		asked, limit int64
		over         bool
	}{
		{"Rate limit reached for gpt-5.1 on tokens per min (TPM): Limit 30000, Used 22999, Requested 12528. Please try again in 11.054s.", 12528, 30000, false},
		{"Rate limit reached for gpt-5.1 on tokens per min (TPM): Limit 30000, Used 0, Requested 45000.", 45000, 30000, true},
		{"Request too large for gpt-5.1 on tokens per min (TPM): Limit 30,000, Requested 45,000.", 45000, 30000, true},
		{"Rate limit reached for requests", 0, 0, false},
		{"Limit 99999999999999999999, Requested 5", 5, 9223372036854775807, false},
	} {
		if asked, limit, over := codexapi.OverLimit(c.message); asked != c.asked || limit != c.limit || over != c.over {
			t.Errorf("%q: %d of %d, %v", c.message, asked, limit, over)
		}
	}
}
