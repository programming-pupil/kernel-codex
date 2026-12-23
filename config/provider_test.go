package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// azure is a user's config.toml that picks a provider of its own. The key
// is in a variable: the file names it, and holds no key.
const azure = `model_provider = "azure"

[model_providers.azure]
name = "Azure"
base_url = "https://example.openai.azure.com/openai"
env_key = "AZURE_OPENAI_API_KEY"
query_params = { api-version = "2025-04-01-preview" }
stream_max_retries = 10
stream_idle_timeout_ms = 300000
`

// TestModelProviders: the config picks a provider, and defines its own,
// field by field as Codex's [model_providers.<id>] does. Lesson 26.
func TestModelProviders(t *testing.T) {
	v, warnings := enforce(t, adminHome(t, azure, ""))
	if len(warnings) > 0 {
		t.Errorf("warnings: %q", warnings)
	}
	p := v.ModelProviders["azure"]
	if v.ModelProvider != "azure" || p.Name != "Azure" || p.EnvKey != "AZURE_OPENAI_API_KEY" ||
		p.QueryParams["api-version"] != "2025-04-01-preview" || p.StreamRetries() != 10 || p.IdleTimeout().Seconds() != 300 {
		t.Errorf("model_provider %q, azure %+v", v.ModelProvider, p)
	}
}

// TestModelProvidersChecked: a key of a provider kcodex does not read is
// one more unknown key, with the layer that sets it, or, with
// -strict-config, an error that says where; a value of the wrong type is
// an error that says the key and the layer. request_max_retries is
// Codex's HTTP layer, which kcodex has not (Lesson 15).
func TestModelProvidersChecked(t *testing.T) {
	o := adminHome(t, azure+"request_max_retries = 4\nbase_ulr = \"x\"\n", "")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range s.Unknown() {
		got = append(got, KeyPath(u.Path))
	}
	if strings.Join(got, " ") != "model_providers.azure.base_ulr model_providers.azure.request_max_retries" {
		t.Errorf("unknown: %v", got)
	}
	o.Strict = true
	if _, err := Load(o); err == nil || !strings.Contains(err.Error(), "config.toml:10:1: unknown configuration field `model_providers.azure.request_max_retries`") {
		t.Errorf("strict: %v", err)
	}
	s, err = Load(adminHome(t, strings.Replace(azure, "= 10", `= "ten"`, 1), ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Values(); err == nil || !strings.Contains(err.Error(), `model_providers.azure.stream_max_retries = "ten" (user `) {
		t.Errorf("wrong type: %v", err)
	}
}

// TestRequiredModelProvider: the admin's requirements pick the provider,
// and define it whole: the user's of the same id is replaced, the keys it
// had that the admin's has not are gone too. Each replacement of what the
// user set gets a warning; debug config shows the admin's values, and the
// user's dropped ones. Lesson 26.
func TestRequiredModelProvider(t *testing.T) {
	req := `model_provider = "corp"

[model_providers.corp]
name = "Corp gateway"
base_url = "https://llm.corp.example/v1"
http_headers = { X-Team = "course" }
`
	user := azure + `
[model_providers.corp]
name = "My corp"
base_url = "http://localhost:8080/v1"
env_key = "CORP_TOKEN"
`
	o := adminHome(t, user, req)
	v, warnings := enforce(t, o)
	p := v.ModelProviders["corp"]
	if v.ModelProvider != "corp" || p.Name != "Corp gateway" || p.EnvKey != "" || p.HTTPHeaders["X-Team"] != "course" {
		t.Errorf("model_provider %q, corp %+v", v.ModelProvider, p)
	}
	if v.ModelProviders["azure"].Name != "Azure" {
		t.Error("the user's azure is gone: the requirements did not name it")
	}
	want := []string{`model_provider = "azure" (user `, `is overridden by model_provider = "corp" (requirements, system `,
		"model_providers.corp (user ", "is replaced by the one in the requirements (system "}
	all := strings.Join(warnings, "\n")
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("warnings %q, want %q in them", warnings, w)
		}
	}
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	replaced, err := s.Replaced()
	if err != nil {
		t.Fatal(err)
	}
	if replaced["model_providers.corp.env_key"] != Dropped || replaced["model_providers.corp.name"] != "Corp gateway" ||
		replaced["model_provider"] != "corp" {
		t.Errorf("replaced: %v", replaced)
	}

	// The same definition, from the user: nothing to say.
	if _, warnings := enforce(t, adminHome(t, req, req)); len(warnings) > 0 {
		t.Errorf("same as required, warnings %q", warnings)
	}
	// Nor can it be written over.
	s, err = Load(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Edit{{[]string{"model_provider"}, "azure"}, {[]string{"model_providers", "corp", "base_url"}, "http://x"}} {
		if _, err := s.Write("", e); !errors.Is(err, ErrRequired) {
			t.Errorf("write %s: %v, want ErrRequired", e, err)
		}
	}
	if _, err := s.Write("", Edit{[]string{"model_providers", "azure", "stream_max_retries"}, int64(3)}); err != nil {
		t.Errorf("write a provider the requirements do not name: %v", err)
	}
}

// TestModelProviderAuth: a provider's [auth] table is read, field by
// field; a key in it kcodex does not read is an unknown key, as in any
// other table. Lesson 27.
func TestModelProviderAuth(t *testing.T) {
	gw := `model_provider = "gw"

[model_providers.gw]
name = "Gateway"
base_url = "https://gw.example/v1"

[model_providers.gw.auth]
command = "/usr/local/bin/print-token"
args = ["--audience", "kcodex"]
timeout_ms = 2000
refresh_interval_ms = 0
refresh_interval = 300
`
	s, err := Load(adminHome(t, gw, ""))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range s.Unknown() {
		got = append(got, KeyPath(u.Path))
	}
	if strings.Join(got, " ") != "model_providers.gw.auth.refresh_interval" {
		t.Errorf("unknown: %v", got)
	}
	v, err := s.Values()
	if err != nil {
		t.Fatal(err)
	}
	a := v.ModelProviders["gw"].Auth
	if a == nil || a.Command != "/usr/local/bin/print-token" || strings.Join(a.Args, " ") != "--audience kcodex" ||
		a.Timeout().Milliseconds() != 2000 || a.RefreshInterval() != 0 {
		t.Errorf("auth %+v", a)
	}
}

// TestAuthCwd: the folder an auth command runs in is from the folder of
// the file that says it; no cwd is the folder of the file that names the
// command; -c's is from the working directory; the admin's, from the
// requirements' folder. Lesson 27.
func TestAuthCwd(t *testing.T) {
	user := `[model_providers.a]
name = "A"
base_url = "https://a.example/v1"
auth = { command = "./print-token.sh" }

[model_providers.b]
name = "B"
base_url = "https://b.example/v1"
auth = { command = "print-token", cwd = "bin" }

[model_providers.c]
name = "C"
base_url = "https://c.example/v1"
auth = { command = "print-token", cwd = "/opt/gw" }
`
	req := `[model_providers.corp]
name = "Corp"
base_url = "https://corp.example/v1"
auth = { command = "./corp-token" }
`
	o := adminHome(t, user, req)
	o.Cwd = t.TempDir()
	o.Overrides = []Override{{Path: []string{"model_providers", "a", "auth", "cwd"}, Value: "tools"}}
	v, _ := enforce(t, o)
	for id, want := range map[string]string{"a": filepath.Join(o.Cwd, "tools"), "b": filepath.Join(o.Home, "bin"), "c": "/opt/gw"} {
		if got := v.ModelProviders[id].Auth.Cwd; got != want {
			t.Errorf("%s: cwd %q, want %q", id, got, want)
		}
	}
	o.Overrides = nil
	v, _ = enforce(t, o)
	if got := v.ModelProviders["a"].Auth.Cwd; got != o.Home {
		t.Errorf("a with no cwd: %q, want the folder of config.toml, %q", got, o.Home)
	}
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := s.Requirements.Rules()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := rules.ModelProviders["corp"].Auth.Cwd, filepath.Dir(o.SystemFile); got != want {
		t.Errorf("the admin's: %q, want %q", got, want)
	}
}

// TestProviderCapabilities: [model_providers.<id>.capabilities] is read
// as Codex reads it; a provider that does not say leaves it unset.
// Lesson 37.
func TestProviderCapabilities(t *testing.T) {
	v, warnings := enforce(t, adminHome(t, azure+"\n[model_providers.azure.capabilities]\ncyber_access_programs = true\n", ""))
	if len(warnings) > 0 {
		t.Errorf("warnings: %q", warnings)
	}
	if c := v.ModelProviders["azure"].Capabilities.CyberAccessPrograms; c == nil || !*c {
		t.Errorf("cyber_access_programs %v", c)
	}
	if !v.ModelProviders["azure"].SupportsCyberAccessPrograms("azure") {
		t.Error("azure, said yes: not supported")
	}
	v, _ = enforce(t, adminHome(t, azure, ""))
	if c := v.ModelProviders["azure"].Capabilities.CyberAccessPrograms; c != nil {
		t.Errorf("not said: %v", *c)
	}
}
