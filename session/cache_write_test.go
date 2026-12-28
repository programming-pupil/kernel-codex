package session

import (
	"encoding/json"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
)

// TestTokenCountLine: the session's file has all a request was billed for,
// under Codex's names, in Codex's order. Lesson 77.
func TestTokenCountLine(t *testing.T) {
	u := &codexapi.Usage{InputTokens: 3317, OutputTokens: 5, TotalTokens: 3322}
	u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens = 2862, 452
	it, ok := persisted(Event{ID: "1", Msg: TurnEvent{engine.ReplyReceived{Reply: &codexapi.Response{Usage: u}}}})
	got, err := json.Marshal(it.Payload)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	const want = `{"type":"token_count","info":{"last_token_usage":{"input_tokens":3317,"cached_input_tokens":2862,` +
		`"cache_write_input_tokens":452,"output_tokens":5,"reasoning_output_tokens":0,"total_tokens":3322}}}`
	if string(got) != want {
		t.Errorf("the line is\n%s\nwant\n%s", got, want)
	}
}
