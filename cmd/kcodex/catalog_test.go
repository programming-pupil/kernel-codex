package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// corpCatalog is what a gateway lists at its model_catalog_url: a model
// of its own, in Codex's form. Lesson 34.
const corpCatalog = `{"models": [{"slug": "corp-coder", "display_name": "Corp Coder",
	"visibility": "list", "priority": 1, "supported_in_api": true,
	"default_reasoning_level": "medium", "supported_reasoning_levels": [
		{"effort": "low", "description": "fast"}, {"effort": "medium", "description": "balanced"}],
	"support_verbosity": false, "shell_type": "shell_command",
	"truncation_policy": {"mode": "tokens", "limit": 10000}, "context_window": 64000}]}`

// corpConfig is a config whose provider has a catalog at api's
// /corp/models, and its model, corp-coder.
func corpConfig(api *apitest.Server) string {
	return `model_provider = "corp"
model = "corp-coder"

[model_providers.corp]
name = "Corp gateway"
base_url = "` + api.URL() + `"
experimental_bearer_token = "test-token-1"
model_catalog_url = "` + api.ModelsURL("/corp/models") + `"
`
}

// TestExecModelCatalog: exec takes the model's entry from the catalog the
// provider lists, sent with its key, for client_version 0.172.0; a second
// exec, within five minutes, takes it from the cache in the kcodex home,
// and asks the server nothing. Lesson 34.
func TestExecModelCatalog(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
	api.ServeModels("/corp/models", func(int) apitest.ModelsReply {
		return apitest.ModelsReply{Catalog: []byte(corpCatalog), ETag: `"v1"`}
	})
	home := configHome(t, corpConfig(api), "")
	workDir(t)
	for i := range 2 {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exec %d: exit %d: %s", i+1, code, stderr.String())
		}
		if s := "context window: 60,800 tokens (95% of 64,000)\n"; !strings.Contains(stderr.String(), s) {
			t.Errorf("exec %d: stderr is missing %q:\n%s", i+1, s, stderr.String())
		}
		if strings.Contains(stderr.String(), "warning") {
			t.Errorf("exec %d: %s", i+1, stderr.String())
		}
	}
	if n := api.ModelsFetched(); n != 1 {
		t.Errorf("the catalog was fetched %d times, want 1", n)
	}
	get := api.Requests()[0]
	if get.Path != "/corp/models" || get.Query.Get("client_version") != "0.172.0" ||
		get.Header.Get("Authorization") != "Bearer test-token-1" {
		t.Errorf("GET %s?%s, Authorization %q", get.Path, get.Query.Encode(), get.Header.Get("Authorization"))
	}
	b, err := os.ReadFile(filepath.Join(home, "models_cache.json"))
	if err != nil || !bytes.Contains(b, []byte(`"etag": "\"v1\""`)) || bytes.Contains(b, []byte("test-token-1")) {
		t.Errorf("cache: %v\n%s", err, b)
	}
}

// TestExecModelCatalogFit: high, which corp-coder does not list, comes
// down to medium, the highest it lists below; the header says so, and
// the request sends it.
func TestExecModelCatalogFit(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	api.ServeModels("/corp/models", func(int) apitest.ModelsReply {
		return apitest.ModelsReply{Catalog: []byte(corpCatalog), ETag: `"v1"`}
	})
	configHome(t, "model_reasoning_effort = \"high\"\n"+corpConfig(api), "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if s := "reasoning effort: medium\n"; !strings.Contains(stderr.String(), s) {
		t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
	}
	if p := api.Prompts(); len(p) != 1 || p[0].Reasoning == nil || p[0].Reasoning.Effort != "medium" {
		t.Errorf("sent %+v", p)
	}
}

// TestExecModelsETag: the reply says the catalog is now "v2": exec, which
// ends after its one turn, still waits for the catalog to come, and the
// next exec finds it in the cache.
func TestExecModelsETag(t *testing.T) {
	reply := modeltest.Answer("好。")
	reply.Header = http.Header{codexapi.ModelsETagHeader: {`"v2"`}}
	api := apitest.New(t, reply)
	api.ServeModels("/corp/models", func(n int) apitest.ModelsReply {
		return apitest.ModelsReply{Catalog: []byte(corpCatalog), ETag: `"v` + string(rune('0'+n)) + `"`}
	})
	home := configHome(t, corpConfig(api), "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if n := api.ModelsFetched(); n != 2 {
		t.Errorf("the catalog was fetched %d times, want 2: at the start, and for the reply's ETag", n)
	}
	if b, err := os.ReadFile(filepath.Join(home, "models_cache.json")); err != nil || !bytes.Contains(b, []byte(`"etag": "\"v2\""`)) {
		t.Errorf("cache: %v\n%s", err, b)
	}
}

// TestExecModelCatalogFails: a catalog the server does not send leaves
// no models: the turn goes on, on the fallback entry, after two warnings.
func TestExecModelCatalogFails(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	api.ServeModels("/corp/models", func(int) apitest.ModelsReply {
		return apitest.ModelsReply{Err: &codexapi.APIError{StatusCode: http.StatusBadGateway, Message: "upstream down"}}
	})
	configHome(t, corpConfig(api), "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 || stdout.String() != "好。\n" {
		t.Fatalf("exit %d, stdout %q: %s", code, stdout.String(), stderr.String())
	}
	for _, s := range []string{"kcodex: warning: model catalog: ", "upstream down",
		"kcodex: warning: Model metadata for `corp-coder` not found."} {
		if !strings.Contains(stderr.String(), s) {
			t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
		}
	}
}

// TestDebugModelsCatalog: debug models shows the provider's catalog and
// where it came from: fetched, then from the cache; -refresh asks again;
// -bundled shows the built-in one, and asks nothing; the entry of a
// model says it is the server's.
func TestDebugModelsCatalog(t *testing.T) {
	api := apitest.New(t)
	api.ServeModels("/corp/models", func(n int) apitest.ModelsReply {
		return apitest.ModelsReply{Catalog: []byte(corpCatalog), ETag: `"v` + string(rune('0'+n)) + `"`}
	})
	configHome(t, corpConfig(api), "")
	debug := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "models"}, args...), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("debug models %v: exit %d: %s", args, code, stderr.String())
		}
		return stdout.String()
	}
	want := func(out string, s ...string) {
		t.Helper()
		for _, s := range s {
			if !strings.Contains(out, s) {
				t.Errorf("stdout is missing %q:\n%s", s, out)
			}
		}
	}
	want(debug(), "catalog: model_catalog_url of corp, 1 model\nstatus:  fetched now, etag \"v1\"; cache not used: no cache yet\n",
		"corp-coder                 list      64,000         -  10,000 tokens  medium of low, medium\n")
	want(debug(), "status:  from the cache, fetched ", ", etag \"v1\"\n")
	want(debug("-refresh"), "status:  fetched now, etag \"v2\"\n")
	want(debug("-bundled"), "catalog: built in, 14 models\n")
	want(debug("corp-coder"), "from:              server, entry Corp Coder\n")
	if n := api.ModelsFetched(); n != 2 {
		t.Errorf("the catalog was fetched %d times, want 2", n)
	}
}
