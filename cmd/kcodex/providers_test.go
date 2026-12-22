package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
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

// execTo runs exec with the config user, the variables vars set and every
// other one of the providers' blank, in a work directory of its own.
func execTo(t *testing.T, user string, vars map[string]string) (code int, stdout, stderr string) {
	t.Helper()
	configHome(t, user, "")
	for _, v := range []string{"OPENAI_BASE_URL", "OPENAI_API_KEY", "OPENAI_ORGANIZATION", "OPENAI_PROJECT", "AZURE_OPENAI_API_KEY"} {
		t.Setenv(v, vars[v])
	}
	workDir(t)
	var out, errOut bytes.Buffer
	code = run([]string{"exec", "说好"}, &out, &errOut)
	return code, out.String(), errOut.String()
}

// TestExecProvider: exec sends to the provider model_provider picks. An
// Azure-like one: its address ends in /openai, its query has the
// api-version, its key is in the variable env_key names. The header says
// which provider it is. Lesson 26.
func TestExecProvider(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	code, stdout, stderr := execTo(t, `model_provider = "azure"

[model_providers.azure]
name = "Azure"
base_url = "`+api.At("/openai")+`"
env_key = "AZURE_OPENAI_API_KEY"
query_params = { api-version = "2025-04-01-preview" }
`, map[string]string{"AZURE_OPENAI_API_KEY": "test-key-2", "OPENAI_API_KEY": "test-key-1"})
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	r := api.Requests()[0]
	if r.Path != "/openai/responses" || r.Query.Get("api-version") != "2025-04-01-preview" ||
		r.Header.Get("Authorization") != "Bearer test-key-2" {
		t.Errorf("sent %s?%s, Authorization %q", r.Path, r.Query.Encode(), r.Header.Get("Authorization"))
	}
	if !strings.Contains(stderr, "\nprovider: azure\n") {
		t.Errorf("no provider in the header:\n%s", stderr)
	}
}

// TestExecProviderNoKey: a provider with no env_key, that does not require
// OpenAI's key, is sent no key at all: a server on this machine, like
// Ollama. OPENAI_API_KEY need not be set.
func TestExecProviderNoKey(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	code, _, stderr := execTo(t, "model_provider = \"local\"\n[model_providers.local]\nname = \"Local\"\nbase_url = \""+api.URL()+"\"\n", nil)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if h := api.Requests()[0].Header; h.Get("Authorization") != "" {
		t.Errorf("Authorization %q, want none", h.Get("Authorization"))
	}
}

// TestExecOpenAIHeaders: the built-in openai sends OPENAI_ORGANIZATION
// and OPENAI_PROJECT, if set, as headers; one blank is not sent.
func TestExecOpenAIHeaders(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	code, _, stderr := execTo(t, "openai_base_url = \""+api.URL()+"\"\n",
		map[string]string{"OPENAI_API_KEY": "test-key-1", "OPENAI_PROJECT": "proj-test", "OPENAI_ORGANIZATION": " "})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	h := api.Requests()[0].Header
	if h.Get("OpenAI-Project") != "proj-test" || h.Get("Authorization") != "Bearer test-key-1" || len(h.Values("OpenAI-Organization")) != 0 {
		t.Errorf("headers: %v", h)
	}
	if !strings.Contains(stderr, "\nprovider: openai\n") {
		t.Errorf("no provider in the header:\n%s", stderr)
	}
}

// TestExecProviderErrors: what is wrong with the provider ends exec
// before any request, and says what.
func TestExecProviderErrors(t *testing.T) {
	azure := "model_provider = \"azure\"\n[model_providers.azure]\nname = \"Azure\"\nbase_url = \"http://127.0.0.1:1/openai\"\nenv_key = \"AZURE_OPENAI_API_KEY\"\n"
	// Were the built-in id taken, the request would go here: never to
	// OpenAI, and once only.
	mine := apitest.New(t)
	for _, tc := range []struct{ name, user, want string }{
		{"no key", azure, "kcodex: missing environment variable: `AZURE_OPENAI_API_KEY`\n"},
		{"not defined", "model_provider = \"azure\"\n", "kcodex: model provider `azure` not found\n"},
		{"built in", "[model_providers.openai]\nname = \"Mine\"\nbase_url = \"" + mine.URL() + "\"\nstream_max_retries = 0\n",
			"kcodex: model_providers contains reserved built-in provider IDs: `openai`."},
		{"wire", strings.Replace(azure, "name =", "wire_api = \"grpc\"\nname =", 1), "kcodex: model_providers.azure: wire_api = \"grpc\": want \"responses\" or \"chat\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := execTo(t, tc.user, map[string]string{"OPENAI_API_KEY": "test-key-1"})
			if code != 1 || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit %d, stderr:\n%s\nwant %q", code, stderr, tc.want)
			}
		})
	}
}

// TestExecProviderRetries: how often a request goes out again is the
// provider's stream_max_retries; 0 is not once.
func TestExecProviderRetries(t *testing.T) {
	fail := modeltest.Fail(&codexapi.APIError{StatusCode: 500, Code: "server_error", Message: "The server had an error."})
	for _, tc := range []struct {
		retries  string
		requests int
		say      string
	}{{"1", 2, "reconnecting 1/1 in "}, {"0", 1, "ERROR: request 1: HTTP 500 server_error"}} {
		t.Run(tc.retries, func(t *testing.T) {
			api := apitest.New(t, slices.Repeat([]modeltest.Reply{fail}, tc.requests)...)
			code, _, stderr := execTo(t, "model_provider = \"local\"\n[model_providers.local]\nname = \"Local\"\nbase_url = \""+
				api.URL()+"\"\nstream_max_retries = "+tc.retries+"\n", nil)
			if n := len(api.Requests()); code != 1 || n != tc.requests || !strings.Contains(stderr, tc.say) {
				t.Errorf("exit %d, %d requests, want %d; stderr:\n%s", code, n, tc.requests, stderr)
			}
		})
	}
}

// TestExecIgnoresOpenAIBaseURL: exec does not read $OPENAI_BASE_URL: the
// requests go to openai_base_url, and a warning says the variable was
// ignored. Not when it says the same address, nor when the provider is
// not openai: then it would not have mattered. Lesson 26.
func TestExecIgnoresOpenAIBaseURL(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))
	elsewhere := apitest.New(t) // a request here fails the test
	local := "model_provider = \"local\"\n[model_providers.local]\nname = \"Local\"\nbase_url = \"" + api.URL() + "\"\n"
	for _, tc := range []struct {
		name, user, env, warning string
	}{
		{"elsewhere", "openai_base_url = \"" + api.URL() + "\"\n", elsewhere.URL(),
			`kcodex: warning: OPENAI_BASE_URL = "` + elsewhere.URL() + `" is ignored: exec sends to openai_base_url (` + api.URL() + `/responses); set that in config.toml.`},
		{"the same", "openai_base_url = \"" + api.URL() + "\"\n", api.URL(), ""},
		{"not openai", local, elsewhere.URL(), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := execTo(t, tc.user, map[string]string{"OPENAI_BASE_URL": tc.env, "OPENAI_API_KEY": "test-key-1"})
			if code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			if got := strings.Contains(stderr, "OPENAI_BASE_URL"); got != (tc.warning != "") || !strings.Contains(stderr, tc.warning) {
				t.Errorf("stderr:\n%s\nwant warning %q", stderr, tc.warning)
			}
		})
	}
	if n := len(api.Requests()); n != 3 {
		t.Errorf("%d requests to openai_base_url, want 3", n)
	}
}

// TestDebugProviders: debug providers lists every provider, the selected
// one marked; where it sends, whether its variables are set. Never a
// key, nor a header's or a query parameter's value. Lesson 26.
func TestDebugProviders(t *testing.T) {
	configHome(t, `model_provider = "azure"

[model_providers.azure]
name = "Azure"
base_url = "https://example.openai.azure.com/openai"
env_key = "AZURE_OPENAI_API_KEY"
query_params = { api-version = "2025-04-01-preview" }
http_headers = { api-key = "test-key-3" }
stream_max_retries = 10
`, "")
	t.Setenv("AZURE_OPENAI_API_KEY", "test-key-2")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_PROJECT", "proj-test")
	t.Setenv("OPENAI_ORGANIZATION", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "providers"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	out := stdout.String()
	for _, s := range []string{
		"* azure (Azure)\n    url:          https://example.openai.azure.com/openai/responses?api-version=<redacted>\n" +
			"    key:          $AZURE_OPENAI_API_KEY (set)\n    header:       api-key: <redacted>\n" +
			"    retries:      10\n    idle timeout: 5m0s\n",
		"  ollama (gpt-oss)\n    url:          http://localhost:11434/v1/responses\n    key:          none\n",
		"  openai (OpenAI)\n    url:          https://api.openai.com/v1/responses\n    key:          $OPENAI_API_KEY (not set)\n" +
			"    header:       OpenAI-Organization: $OPENAI_ORGANIZATION (not set)\n    header:       OpenAI-Project: $OPENAI_PROJECT (set)\n",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in\n%s", s, out)
		}
	}
	for _, secret := range []string{"test-key-2", "test-key-3", "2025-04-01-preview", "proj-test"} {
		if strings.Contains(out+stderr.String(), secret) {
			t.Errorf("%q printed:\n%s", secret, out)
		}
	}

	// A model_provider that is not there: the list, then the error.
	configHome(t, "model_provider = \"azure\"\n", "")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"debug", "providers"}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stdout.String(), "  openai (OpenAI)") || stderr.String() != "kcodex: model provider `azure` not found\n" {
		t.Errorf("exit %d, stdout:\n%s\nstderr: %s", code, &stdout, &stderr)
	}
}
