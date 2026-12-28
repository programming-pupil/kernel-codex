package codexapi

import (
	"encoding/json"
	"testing"
)

// TestUsageCacheWrite: the three parts of the input, as a reply says them: in
// the cache already, kept now, neither. Lesson 77.
func TestUsageCacheWrite(t *testing.T) {
	var u Usage
	if err := json.Unmarshal([]byte(`{"input_tokens":3317,"input_tokens_details":{"cache_write_tokens":452,
		"cache_write_tokens_details":{"ttl_12h_tokens":0,"ttl_30m_tokens":452},"cached_tokens":2862},
		"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":3322}`), &u); err != nil {
		t.Fatal(err)
	}
	read, written := u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens
	if read != 2862 || written != 452 || u.InputTokens-read-written != 3 {
		t.Errorf("read %d, written %d of %d; want 2862, 452 and 3 left", read, written, u.InputTokens)
	}
}
