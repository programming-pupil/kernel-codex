package provider_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/provider"
)

// TestChatURL: a provider that speaks Chat Completions sends to
// /chat/completions; one that says nothing, or responses, to /responses.
// Lesson 31.
func TestChatURL(t *testing.T) {
	for _, tt := range []struct {
		wire string
		chat bool
		url  string
	}{
		{"", false, "https://llm.example/v1/responses"},
		{"responses", false, "https://llm.example/v1/responses"},
		{"chat", true, "https://llm.example/v1/chat/completions?key=<redacted>"},
	} {
		p := provider.Info{Name: "corp", BaseURL: "https://llm.example/v1/", WireAPI: tt.wire}
		if tt.chat {
			p.QueryParams = map[string]string{"key": "test-token-1"}
		}
		if p.Chat() != tt.chat || p.URL() != tt.url {
			t.Errorf("wire_api %q: Chat %v, URL %s; want %v, %s", tt.wire, p.Chat(), p.URL(), tt.chat, tt.url)
		}
	}
}
