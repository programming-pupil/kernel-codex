package provider_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/spend"
)

// env is an environment for a test: what it does not have is not set.
func env(vars map[string]string) provider.LookupEnv {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func ptr[T any](v T) *T { return &v }

// TestBuiltIn: kcodex has openai, at openai_base_url, with OpenAI's key;
// ollama and lmstudio, on this machine, with none.
func TestBuiltIn(t *testing.T) {
	all := provider.BuiltIn("https://proxy.example/v1")
	if got := slices.Sorted(maps.Keys(all)); !slices.Equal(got, []string{"lmstudio", "ollama", "openai"}) {
		t.Fatalf("built in: %v", got)
	}
	if p := all["openai"]; p.BaseURL != "https://proxy.example/v1" || p.KeySource() != "OPENAI_API_KEY" {
		t.Errorf("openai: %+v", p)
	}
	if p := all["ollama"]; p.BaseURL != "http://localhost:11434/v1" || p.KeySource() != "" {
		t.Errorf("ollama: %+v", p)
	}
	if u := provider.BuiltIn("")["openai"].URL(); u != "https://api.openai.com/v1/responses" {
		t.Errorf("openai with no openai_base_url sends to %s", u)
	}
}

// TestMerge: the config adds providers under ids of its own. A built-in
// id, or one Codex keeps for a provider kcodex has not, is refused, all
// of them named, with Codex's words; so is a provider with no name, or one
// that speaks Chat Completions.
func TestMerge(t *testing.T) {
	builtIn := provider.BuiltIn("")
	all, err := provider.Merge(builtIn, map[string]provider.Info{
		"azure": {Name: "Azure", BaseURL: "https://example.openai.azure.com/openai"}})
	if err != nil || all["azure"].Name != "Azure" || len(all) != 4 {
		t.Fatalf("merge: %v, %v", all, err)
	}
	if _, ok := builtIn["azure"]; ok {
		t.Fatal("Merge changed the built-in map")
	}
	for _, tc := range []struct {
		name       string
		configured map[string]provider.Info
		want       string
	}{
		{"built in", map[string]provider.Info{"openai": {Name: "Mine", BaseURL: "http://x"}, "ollama": {Name: "Mine"}},
			"model_providers contains reserved built-in provider IDs: `ollama`, `openai`. Built-in providers cannot be overridden. Rename your custom provider (for example, `openai-custom`)"},
		{"Codex's", map[string]provider.Info{"gcp": {Name: "Vertex"}}, "reserved built-in provider IDs: `gcp`."},
		{"no name", map[string]provider.Info{"corp": {BaseURL: "http://x"}}, "model_providers.corp: provider name must not be empty"},
		{"wire", map[string]provider.Info{"corp": {Name: "Corp", WireAPI: "grpc"}}, `model_providers.corp: wire_api = "grpc": want "responses" or "chat"`},
		{"negative", map[string]provider.Info{"corp": {Name: "Corp", StreamMaxRetries: ptr(-1)}}, "stream_max_retries = -1"},
		{"a price below nothing", map[string]provider.Info{"corp": {Name: "Corp", ModelPrices: map[string]provider.Price{"m": {Input: -1}}}}, `model_providers.corp: model_prices."m": "-1" is not an amount in dollars`},
		{"no wait", map[string]provider.Info{"corp": {Name: "Corp", StreamIdleTimeoutMS: ptr[int64](0)}}, "stream_idle_timeout_ms = 0"},
	} {
		if _, err := provider.Merge(builtIn, tc.configured); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

// TestSelect: no model_provider is openai; one that is not there is an
// error.
func TestSelect(t *testing.T) {
	all := provider.BuiltIn("")
	if p, err := provider.Select("", all); err != nil || p.Name != "OpenAI" {
		t.Errorf(`Select(""): %+v, %v`, p, err)
	}
	if _, err := provider.Select("azure", all); err == nil || err.Error() != "model provider `azure` not found" {
		t.Errorf("Select(azure): %v", err)
	}
}

// TestRetriesAndWait: each provider says how often to try again, at most
// 100 times, and how long a reply may stay quiet; not said, Codex's 5 and
// 300 seconds. 0 retries is none.
func TestRetriesAndWait(t *testing.T) {
	for _, tc := range []struct {
		retries *int
		want    int
	}{{nil, 5}, {ptr(0), 0}, {ptr(10), 10}, {ptr(100), 100}, {ptr(1000), 100}} {
		if got := (provider.Info{StreamMaxRetries: tc.retries}).StreamRetries(); got != tc.want {
			t.Errorf("stream_max_retries %v: %d, want %d", tc.retries, got, tc.want)
		}
	}
	if d := (provider.Info{}).IdleTimeout(); d != 300*time.Second {
		t.Errorf("idle timeout not set: %v", d)
	}
	if d := (provider.Info{StreamIdleTimeoutMS: ptr[int64](2500)}).IdleTimeout(); d != 2500*time.Millisecond {
		t.Errorf("idle timeout 2500ms: %v", d)
	}
}

// TestKey: the key comes from env_key's variable, else from OpenAI's if
// the provider requires it, else there is none. A variable missing or
// blank is an error that names it.
func TestKey(t *testing.T) {
	vars := env(map[string]string{"OPENAI_API_KEY": "test-key-1", "AZURE_OPENAI_API_KEY": "test-key-2", "BLANK": "  "})
	for _, tc := range []struct {
		name    string
		p       provider.Info
		key     string
		wantErr string
	}{
		{"env_key", provider.Info{EnvKey: "AZURE_OPENAI_API_KEY"}, "test-key-2", ""},
		{"env_key first", provider.Info{EnvKey: "AZURE_OPENAI_API_KEY", RequiresOpenAIAuth: true}, "test-key-2", ""},
		{"OpenAI's", provider.Info{RequiresOpenAIAuth: true}, "test-key-1", ""},
		{"none", provider.Info{}, "", ""},
		{"blank", provider.Info{EnvKey: "BLANK"}, "", "missing environment variable: `BLANK`"},
		{"not set", provider.Info{EnvKey: "MISTRAL_API_KEY"}, "", "missing environment variable: `MISTRAL_API_KEY`"},
	} {
		key, err := tc.p.Key(vars)
		if key != tc.key || (err == nil) != (tc.wantErr == "") || err != nil && err.Error() != tc.wantErr {
			t.Errorf("%s: %q, %v", tc.name, key, err)
		}
	}
	if _, err := (provider.Info{RequiresOpenAIAuth: true}).Key(env(nil)); err == nil || err.Error() != "OPENAI_API_KEY is not set" {
		t.Errorf("no OpenAI key: %v", err)
	}
}

// TestHeaderAndURL: http_headers go as they are, env_http_headers only if
// the variable is set and not blank; a name no header may have is left
// out. The URL written for people hides the query's values.
func TestHeaderAndURL(t *testing.T) {
	p := provider.Info{
		BaseURL:        "https://example.openai.azure.com/openai/",
		QueryParams:    map[string]string{"api-version": "2025-04-01-preview"},
		HTTPHeaders:    map[string]string{"X-Team": "course", "bad name": "x"},
		EnvHTTPHeaders: map[string]string{"OpenAI-Project": "OPENAI_PROJECT", "OpenAI-Organization": "OPENAI_ORGANIZATION"},
	}
	h := p.Header(env(map[string]string{"OPENAI_PROJECT": "proj-test", "OPENAI_ORGANIZATION": " "}))
	if len(h) != 2 || h.Get("X-Team") != "course" || h.Get("OpenAI-Project") != "proj-test" {
		t.Errorf("headers: %v", h)
	}
	if u := p.URL(); u != "https://example.openai.azure.com/openai/responses?api-version=<redacted>" {
		t.Errorf("URL: %s", u)
	}
}

// TestClient: a client made from a provider sends to its address, with
// its query, its headers, its key, and waits as long as it says.
func TestClient(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"))
	p := provider.Info{Name: "Azure", BaseURL: s.At("/openai"), EnvKey: "AZURE_OPENAI_API_KEY",
		QueryParams: map[string]string{"api-version": "2025-04-01-preview"},
		HTTPHeaders: map[string]string{"X-Team": "course"}, StreamIdleTimeoutMS: ptr[int64](2500)}
	c, err := p.Client(env(map[string]string{"AZURE_OPENAI_API_KEY": "test-key-2"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.IdleTimeout != 2500*time.Millisecond {
		t.Errorf("idle timeout %v", c.IdleTimeout)
	}
	st, err := c.Stream(context.Background(), codexapi.ResponsesRequest{Model: "my-deployment",
		Input: []codexapi.Item{codexapi.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Recv(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	r := s.Requests()[0]
	if r.Path != "/openai/responses" || r.Query.Get("api-version") != "2025-04-01-preview" ||
		r.Header.Get("Authorization") != "Bearer test-key-2" || r.Header.Get("X-Team") != "course" {
		t.Errorf("sent %s?%s with %v", r.Path, r.Query.Encode(), r.Header)
	}
	if _, err := p.Client(env(nil)); err == nil {
		t.Error("no key, and a client")
	}
}

// TestPrices: a provider's own prices are for its models, and nobody else's.
// Lesson 89.
func TestPrices(t *testing.T) {
	all, err := provider.Merge(provider.BuiltIn(""), map[string]provider.Info{
		"corp": {Name: "Corp", ModelPrices: map[string]provider.Price{"house": {Input: 0.3, Output: 1.2, CachedInput: ptr(0.03)}}},
		"free": {Name: "Free"}})
	if err != nil {
		t.Fatal(err)
	}
	prices := provider.Prices(all)
	r, err := prices.Rates(spend.Kind{Provider: "corp", Model: "house", Tier: "default"})
	if err != nil || r.Input != 300_000 || r.Output != 1_200_000 || r.Cached != 30_000 || r.Written != r.Input || r.Search != 0 {
		t.Errorf("%+v, %v", r, err)
	}
	for _, k := range []spend.Kind{{Provider: "free", Model: "house"}, {Provider: "corp", Model: "gpt-6-luna"}, {Provider: "openai", Model: "house"}} {
		if r, err := prices.Rates(k); err == nil {
			t.Errorf("%+v costs %+v", k, r)
		}
	}
}
