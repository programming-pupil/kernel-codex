package provider_test

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// TestSearchModes: how far a provider's web search goes, of what is
// allowed. Lesson 63.
func TestSearchModes(t *testing.T) {
	const d, c, i, l = websearch.Disabled, websearch.Cached, websearch.Indexed, websearch.Live
	yes, no := true, false
	with := func(caps provider.Capabilities) provider.Info {
		return provider.Info{Name: "Gateway", Capabilities: caps}
	}
	for _, tt := range []struct {
		name    string
		p       provider.Info
		allowed []websearch.Mode
		want    []websearch.Mode
	}{
		{"openai", provider.BuiltIn("")[provider.OpenAI], websearch.Modes, []websearch.Mode{d, c, i, l}},
		{"openai, an admin's list", provider.BuiltIn("")[provider.OpenAI], []websearch.Mode{l}, []websearch.Mode{d, l}},
		{"on this machine", provider.BuiltIn("")[provider.Ollama], websearch.Modes, []websearch.Mode{d}},
		{"on this machine", provider.BuiltIn("")[provider.LMStudio], websearch.Modes, []websearch.Mode{d}},
		{"one that says nothing", with(provider.Capabilities{}), websearch.Modes, []websearch.Mode{d, c, i, l}},
		{"no search", with(provider.Capabilities{WebSearch: &no, ExternalWebAccess: &yes}), websearch.Modes, []websearch.Mode{d}},
		{"no pages", with(provider.Capabilities{WebSearch: &yes, ExternalWebAccess: &no}), websearch.Modes, []websearch.Mode{d, c}},
		{"no pages, and only live allowed", with(provider.Capabilities{ExternalWebAccess: &no}), []websearch.Mode{l}, []websearch.Mode{d}},
		{"Chat Completions", provider.Info{WireAPI: "chat", Capabilities: provider.Capabilities{WebSearch: &yes}}, websearch.Modes, []websearch.Mode{d}},
	} {
		if got := tt.p.SearchModes(tt.allowed); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
