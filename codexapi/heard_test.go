package codexapi

import (
	"errors"
	"testing"
	"time"
)

// TestWebsocketRefusalHeard: over a WebSocket a refusal has its headers in the
// event: whoever listens hears them, as those of a 429; and they say when to
// try again, and whether to.
func TestWebsocketRefusalHeard(t *testing.T) {
	var got []Heard
	d := &wsDecoder{hears: func(h Heard) { got = append(got, h) }}
	before := time.Now()
	_, err := d.next(`{"type":"error","status":429,"error":{"type":"usage_limit_reached","message":"no","resets_at":1804675800,"headers":{"x-codex-primary-used-percent":100}},` +
		`"headers":{"X-Codex-Primary-Window-Minutes":"300","x-should-retry":"false","retry-after-ms":1500,"x-codex-rate-limit-reached-type":"rate_limit_reached","x-codex-active-limit":"codex_other","x-codex-other-limit-name":"Other models","date":null}}`)
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatal(err)
	}
	if wait := ae.RetryAt.Sub(before); !ae.NoRetry || ae.Reached != "rate_limit_reached" || ae.LimitName != "Other models" || ae.ResetsAt != 1804675800 || wait < 1500*time.Millisecond || wait > time.Minute {
		t.Errorf("%+v", ae)
	}
	if len(got) != 1 || got[0].Header.Get("x-codex-primary-used-percent") != "100" || got[0].Header.Get("x-codex-primary-window-minutes") != "300" || got[0].Header.Get("Date") != "" {
		t.Errorf("heard %+v", got)
	}
}
