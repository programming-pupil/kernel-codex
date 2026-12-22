package provider_test

import (
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/provider"
)

// Lesson 32: which providers speak WebSocket, and how long a handshake
// may take.
func TestWebsockets(t *testing.T) {
	if !provider.BuiltIn("")[provider.OpenAI].SupportsWebsockets {
		t.Error("openai at OpenAI's own address: no WebSocket")
	}
	if provider.BuiltIn("http://127.0.0.1:8080/v1")[provider.OpenAI].SupportsWebsockets {
		t.Error("openai at another address: WebSocket")
	}
	for _, id := range []string{provider.Ollama, provider.LMStudio} {
		if provider.BuiltIn("")[id].SupportsWebsockets {
			t.Errorf("%s: WebSocket", id)
		}
	}

	p := provider.Info{Name: "x", BaseURL: "http://127.0.0.1:1/v1"}
	if got := p.ConnectTimeout(); got != 15*time.Second {
		t.Errorf("default handshake timeout %v", got)
	}
	ms := int64(2500)
	p.WebsocketConnectTimeoutMS = &ms
	if got := p.ConnectTimeout(); got != 2500*time.Millisecond {
		t.Errorf("handshake timeout %v", got)
	}
	c, err := p.Client(func(string) (string, bool) { return "", false })
	if err != nil || c.ConnectTimeout != 2500*time.Millisecond {
		t.Errorf("client's handshake timeout %v, %v", c.ConnectTimeout, err)
	}

	zero := int64(0)
	for _, tc := range []struct {
		p    provider.Info
		want string
	}{
		{provider.Info{Name: "x", WebsocketConnectTimeoutMS: &zero}, "websocket_connect_timeout_ms = 0: it must be more than 0"},
		{provider.Info{Name: "x", WireAPI: "chat", SupportsWebsockets: true}, `wire_api = "chat" cannot be combined with supports_websockets`},
	} {
		if err := tc.p.Check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Check: %v, want %q", err, tc.want)
		}
	}
}
