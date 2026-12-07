package kcodex

import (
	"net/http"
	"testing"

	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestNoRetries: no failed request goes out again, yet a server that
// cannot be reached is waited for, while unbounded_connection_retries is
// on: a provider's stream_max_retries = 0, as Codex takes it. Lesson 26.
func TestNoRetries(t *testing.T) {
	for _, tc := range []struct {
		features map[string]bool
		offline  bool
	}{{nil, true}, {map[string]bool{features.UnboundedConnectionRetries: false}, false}} {
		a, err := New(Config{Model: modeltest.New(t), ModelName: "m", MaxRetries: 7, NoRetries: true, Features: tc.features})
		if err != nil {
			t.Fatal(err)
		}
		if r := a.cfg.Engine.Retry; r.Max != 0 || (r.Offline != nil) != tc.offline {
			t.Errorf("features %v: Max %d, Offline set %v; want 0, %v", tc.features, r.Max, r.Offline != nil, tc.offline)
		}
	}
}

// TestHTTPClient: the requests to BaseURL go out on Config.HTTPClient, a
// client from httpclient, say. Lesson 29.
func TestHTTPClient(t *testing.T) {
	hc := &http.Client{}
	a, err := New(Config{APIKey: "test-key", ModelName: "m", HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := a.cfg.Engine.Model.(model.Streaming); !ok || s.Client.HTTP != hc {
		t.Errorf("Model = %#v, want the Responses API on Config.HTTPClient", a.cfg.Engine.Model)
	}
}
