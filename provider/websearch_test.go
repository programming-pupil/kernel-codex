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

// TestStandaloneWebSearch: only OpenAI's own address is known to have the
// service that web.run asks; another says it in the config, and one that
// speaks Chat Completions cannot. Lesson 64.
func TestStandaloneWebSearch(t *testing.T) {
	for id, p := range provider.BuiltIn("") {
		if p.SupportsStandaloneWebSearch != (id == provider.OpenAI) {
			t.Errorf("%s: %v", id, p.SupportsStandaloneWebSearch)
		}
	}
	if provider.BuiltIn("https://gw.test/v1")[provider.OpenAI].SupportsStandaloneWebSearch {
		t.Error("openai at another address says it has the service")
	}
	p := provider.Info{Name: "Gateway", SupportsStandaloneWebSearch: true}
	if err := p.Check(); err != nil {
		t.Error(err)
	}
	p.WireAPI = "chat"
	if err := p.Check(); err == nil || err.Error() != `wire_api = "chat" cannot be combined with supports_standalone_web_search` {
		t.Errorf("over Chat Completions: %v", err)
	}
}

// TestImageGeneration: the same goes for the Images API. Lesson 69.
func TestImageGeneration(t *testing.T) {
	for id, p := range provider.BuiltIn("") {
		if p.SupportsImageGeneration != (id == provider.OpenAI) {
			t.Errorf("%s: %v", id, p.SupportsImageGeneration)
		}
	}
	if provider.BuiltIn("https://gw.test/v1")[provider.OpenAI].SupportsImageGeneration {
		t.Error("openai at another address says it has the service")
	}
	p := provider.Info{Name: "Gateway", SupportsImageGeneration: true}
	if err := p.Check(); err != nil {
		t.Error(err)
	}
	p.WireAPI = "chat"
	if err := p.Check(); err == nil || err.Error() != `wire_api = "chat" cannot be combined with supports_image_generation` {
		t.Errorf("over Chat Completions: %v", err)
	}
}
