package provider_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/provider"
)

// TestCyberAccessPrograms: may a request to the provider carry an access
// program? capabilities.cyber_access_programs says so when set; not set,
// only the built-in openai does, by its id, as Codex's
// supports_cyber_access_programs: another provider named "OpenAI" at
// OpenAI's address is still not openai. Lesson 37.
func TestCyberAccessPrograms(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name string
		id   string
		p    provider.Info
		want bool
	}{
		{"openai", provider.OpenAI, provider.BuiltIn("")[provider.OpenAI], true},
		{"openai elsewhere", provider.OpenAI, provider.BuiltIn("http://127.0.0.1:8080/v1")[provider.OpenAI], true},
		{"openai, said no", provider.OpenAI, provider.Info{Name: "OpenAI", Capabilities: provider.Capabilities{CyberAccessPrograms: &no}}, false},
		{"ollama", provider.Ollama, provider.BuiltIn("")[provider.Ollama], false},
		{"own, named OpenAI", "gw", provider.Info{Name: "OpenAI", BaseURL: "https://api.openai.com/v1"}, false},
		{"own, said yes", "gw", provider.Info{Name: "Gateway", Capabilities: provider.Capabilities{CyberAccessPrograms: &yes}}, true},
	} {
		if got := tc.p.SupportsCyberAccessPrograms(tc.id); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
