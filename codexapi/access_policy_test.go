package codexapi

import (
	"errors"
	"testing"
)

// TestAccessProgramMessage: stopped for the access program, or by the
// workspace's hook, with no message: Codex's words; with one: the
// server's. Lesson 37.
func TestAccessProgramMessage(t *testing.T) {
	tests := []struct {
		name, data, code, message string
	}{
		{"failed, not enabled",
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"access_program_not_enabled","message":""}}}`,
			"access_program_not_enabled", "The requested access program is not enabled."},
		{"error, invalid",
			`{"type":"error","code":"invalid_access_program"}`,
			"invalid_access_program", "The requested access program cannot be used with this model."},
		{"error, unsupported, a message",
			`{"type":"error","code":"unsupported_access_program","message":"Use standard with this model."}`,
			"unsupported_access_program", "Use standard with this model."},
		{"failed, hook",
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"inference_hook_denied"}}}`,
			"inference_hook_denied", "Your workspace inference hook blocked this request."},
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
