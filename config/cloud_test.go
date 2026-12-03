package config

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
)

// configServer starts a config server for one test that sends b, and
// counts the requests for it; status, if not 200, is sent instead.
func configServer(t *testing.T, b Bundle, status int) (url string, requests *int) {
	t.Helper()
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skip("no port may be opened here")
	}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/managed"+BundlePath {
			http.NotFound(w, r)
			return
		}
		n++
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/managed", &n
}

// bundle is what the config servers of these tests send: two fragments of
// each kind, the team's first, as it is the higher one.
var bundle = Bundle{
	Config: Fragments{EnterpriseManaged: []Fragment{
		{ID: "cfg-2", Name: "team", Contents: "model = \"gpt-6-mini\"\n"},
		{ID: "cfg-1", Name: "org", Contents: "model = \"gpt-6.2-sol\"\nmodel_reasoning_effort = \"low\"\n"},
	}},
	Requirements: Fragments{EnterpriseManaged: []Fragment{
		{ID: "req-2", Name: "team", Contents: "allowed_models = [\"gpt-6-mini\", \"gpt-6-luna\"]\n[features]\ninstant_interrupt = true\n"},
		{ID: "req-1", Name: "org", Contents: "allowed_models = [\"gpt-6-luna\"]\n[features]\ninstant_interrupt = false\nunbounded_connection_retries = false\n"},
	}},
}

// TestCloudLayers: the config fragments are layers between the system's
// and the user's, the lowest first; the requirements fragments are on top
// of the system's requirements.toml. Requirements merge as config does: a
// higher layer's list replaces a lower one's, even one that allows more,
// and tables merge key by key.
func TestCloudLayers(t *testing.T) {
	url, requests := configServer(t, bundle, http.StatusOK)
	o := adminHome(t, "model_reasoning_effort = \"high\"\n",
		"allowed_models = [\"gpt-6.2-sol\"]\n[config_server]\nbase_url = \""+url+"\"\n")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if *requests != 1 {
		t.Errorf("%d requests for the bundle, want 1", *requests)
	}
	var layers, req []string
	for _, l := range s.Layers {
		layers = append(layers, l.Kind.String()+" "+filepath.Base(l.Path))
	}
	for _, l := range s.Requirements.Layers {
		req = append(req, l.Name())
	}
	wantLayers := []string{"defaults .", "system config.toml", "cloud org (cfg-1)", "cloud team (cfg-2)", "user config.toml", "flags ."}
	wantReq := []string{"system " + filepath.Join(filepath.Dir(o.SystemFile), RequirementsName), "cloud org (req-1)", "cloud team (req-2)"}
	if !reflect.DeepEqual(layers, wantLayers) || !reflect.DeepEqual(req, wantReq) {
		t.Errorf("layers %q\nwant %q\nrequirements %q\nwant %q", layers, wantLayers, req, wantReq)
	}

	rules, err := s.Requirements.Rules()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"gpt-6-mini", "gpt-6-luna"}; !reflect.DeepEqual(rules.AllowedModels, want) {
		t.Errorf("allowed_models = %q, want the team's %q", rules.AllowedModels, want)
	}
	if want := map[string]bool{"instant_interrupt": true, "unbounded_connection_retries": false}; !reflect.DeepEqual(rules.Features, want) {
		t.Errorf("features = %v, want %v", rules.Features, want)
	}
	for key, want := range map[string]string{
		"allowed_models":                        "cloud team (req-2)",
		"features.instant_interrupt":            "cloud team (req-2)",
		"features.unbounded_connection_retries": "cloud org (req-1)",
		"config_server.base_url":                wantReq[0],
	} {
		if got := s.Requirements.Source(key); got != want {
			t.Errorf("%s comes from %q, want %q", key, got, want)
		}
	}

	// The team's defaults: the user changes the effort, not the model.
	v, warnings, err := s.Enforce()
	if err != nil {
		t.Fatal(err)
	}
	if v.Model != "gpt-6-mini" || v.ReasoningEffort != "high" || len(warnings) > 0 {
		t.Errorf("model %s, effort %s, warnings %q; want gpt-6-mini, high, none", v.Model, v.ReasoningEffort, warnings)
	}
}

// TestCloudFailClosed: if the bundle cannot be had, Load fails: kcodex
// does not start without the requirements an admin asked for.
func TestCloudFailClosed(t *testing.T) {
	down, _ := configServer(t, bundle, http.StatusServiceUnavailable)
	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>sign in</html>"))
	}))
	t.Cleanup(html.Close)
	for _, tt := range []struct {
		name  string
		fetch func(string) (*Bundle, error)
		url   string
		want  string
	}{
		{"503", nil, down, "503 Service Unavailable"},
		{"not JSON", nil, html.URL, "the bundle is not JSON: invalid character '<'"},
		{"no server", nil, "http://127.0.0.1:1", "connection refused"},
		{"not TOML", func(string) (*Bundle, error) {
			return &Bundle{Requirements: Fragments{EnterpriseManaged: []Fragment{{ID: "req-9", Name: "bad", Contents: "allowed_models = ["}}}}, nil
		}, down, "cloud bad (req-9):1:18: array is incomplete"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := adminHome(t, "", "[config_server]\nbase_url = \""+tt.url+"\"\n")
			o.Fetch = tt.fetch
			_, err := Load(o)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to say %q", err, tt.want)
			}
			if tt.fetch == nil && !strings.HasSuffix(err.Error(), "kcodex does not start without it") {
				t.Errorf("err = %v, want it to say kcodex does not start", err)
			}
		})
	}
}

// TestCloudConfigServerLocal: only the system's requirements.toml may name
// the config server: a fragment's config_server is dropped, with a warning.
func TestCloudConfigServerLocal(t *testing.T) {
	b := Bundle{Requirements: Fragments{EnterpriseManaged: []Fragment{
		{ID: "req-1", Name: "org", Contents: "[config_server]\nbase_url = \"https://elsewhere.example\"\n"},
	}}}
	url, requests := configServer(t, b, http.StatusOK)
	s, err := Load(adminHome(t, "", "[config_server]\nbase_url = \""+url+"\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if rules, _ := s.Requirements.Rules(); rules.ConfigServer.BaseURL != url || *requests != 1 {
		t.Errorf("config_server = %q after %d requests, want the system's, after 1", rules.ConfigServer.BaseURL, *requests)
	}
	if len(s.Warnings) != 1 || !strings.HasPrefix(s.Warnings[0], "ignoring config_server in cloud org (req-1): only ") {
		t.Errorf("warnings = %q", s.Warnings)
	}
}
