package codexapi

import (
	"errors"
	"testing"
)

// TestPolicyMessage: a stop by a safety check that comes with no message
// gets Codex's words for it; one that comes with a message keeps it.
// Lesson 36.
func TestPolicyMessage(t *testing.T) {
	tests := []struct {
		name, data, code, message string
	}{
		{"failed, no message",
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"cyber_policy","message":""}}}`,
			"cyber_policy", "This request has been flagged for possible cybersecurity risk."},
		{"failed, a message",
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"cyber_policy","message":"Flagged."}}}`,
			"cyber_policy", "Flagged."},
		{"error, no message",
			`{"type":"error","code":"bio_policy"}`,
			"bio_policy", "This content was flagged for possible biological risk."},
		{"error, nested, no message",
			`{"type":"error","error":{"code":"content_policy_violation"}}`,
			"content_policy_violation", "The input was rejected by the content policy."},
		{"failed, another code",
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":""}}}`,
			"server_error", "response.failed event received"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeEvent(tt.data)
			var se *StreamError
			if !errors.As(err, &se) || se.Code != tt.code || se.Message != tt.message {
				t.Fatalf("got %v, want %s: %s", err, tt.code, tt.message)
			}
		})
	}
}
