package provider_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/provider"
)

// TestKeyInConfig: experimental_bearer_token is a key written in the
// config; env_key comes first, and its variable not set is an error still,
// with env_key_instructions after it: the user asked for the variable's
// key, not the one in the file. Lesson 27.
func TestKeyInConfig(t *testing.T) {
	vars := env(map[string]string{"GW_TOKEN": "test-token-2", "OPENAI_API_KEY": "test-key-1"})
	for _, tc := range []struct {
		name    string
		p       provider.Info
		key     string
		wantErr string
	}{
		{"in config", provider.Info{ExperimentalBearerToken: "test-token-1"}, "test-token-1", ""},
		{"before OpenAI's", provider.Info{ExperimentalBearerToken: "test-token-1", RequiresOpenAIAuth: true}, "test-token-1", ""},
		{"env_key first", provider.Info{EnvKey: "GW_TOKEN", ExperimentalBearerToken: "test-token-1"}, "test-token-2", ""},
		{"no fallback", provider.Info{EnvKey: "MISSING", ExperimentalBearerToken: "test-token-1"}, "",
			"missing environment variable: `MISSING`"},
		{"instructions", provider.Info{EnvKey: "MISSING", EnvKeyInstructions: "Run `gw-login` and export its token as MISSING."}, "",
			"missing environment variable: `MISSING`. Run `gw-login` and export its token as MISSING."},
	} {
		key, err := tc.p.Key(vars)
		if key != tc.key || (err == nil) != (tc.wantErr == "") || err != nil && err.Error() != tc.wantErr {
			t.Errorf("%s: %q, %v", tc.name, key, err)
		}
	}
	if p := (provider.Info{ExperimentalBearerToken: "test-token-1", RequiresOpenAIAuth: true}); p.KeySource() != "" {
		t.Errorf("KeySource %q: a key in the config is read from no variable", p.KeySource())
	}
}
