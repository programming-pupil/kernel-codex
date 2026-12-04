package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDebugConfigProviders: debug config lists a provider's keys, each
// header's and query parameter's value written <redacted>, as a gateway
// may want a key there; a provider the requirements define whole shows
// their values, and drops the user's they did not keep. Lesson 26.
func TestDebugConfigProviders(t *testing.T) {
	home := configHome(t, `model_provider = "corp"

[model_providers.azure]
name = "Azure"
base_url = "https://example.openai.azure.com/openai"
query_params = { api-version = "2025-04-01-preview" }
http_headers = { api-key = "test-key-2" }

[model_providers.corp]
name = "My corp"
base_url = "http://localhost:8080/v1"
env_key = "CORP_TOKEN"
`, "")
	req := "[model_providers.corp]\nname = \"Corp gateway\"\nbase_url = \"https://llm.corp.example/v1\"\nhttp_headers = { X-Team = \"course\" }\n"
	if err := os.WriteFile(filepath.Join(home, "requirements.toml"), []byte(req), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	out := stdout.String()
	for _, s := range []string{
		"model_providers.azure.query_params.api-version = <redacted>",
		"model_providers.azure.http_headers.api-key = <redacted>",
		"model_providers.azure.base_url = \"https://example.openai.azure.com/openai\"",
		"model_providers.corp.env_key = (dropped)",
		"model_providers.corp.http_headers.X-Team = <redacted>",
		"model_providers.corp.name = \"Corp gateway\"",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in\n%s", s, out)
		}
	}
	for _, secret := range []string{"2025-04-01-preview", "test-key-2", "course"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q is in debug config:\n%s", secret, out)
		}
	}
	if !strings.Contains(stderr.String(), "model_providers.corp (user ") {
		t.Errorf("stderr: %s", &stderr)
	}
}
