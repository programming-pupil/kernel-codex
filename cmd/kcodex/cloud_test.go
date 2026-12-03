package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// configServer starts a config server that sends b, or fails with 503 if
// b is nil.
func configServer(t *testing.T, b *config.Bundle) string {
	t.Helper()
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skip("no port may be opened here")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b == nil || r.URL.Path != config.BundlePath {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestExecConfigServer: the config server's fragments count: its default
// model is used, its requirements pin the model the user picks back to an
// allowed one. A server that does not answer stops exec before any request.
func TestExecConfigServer(t *testing.T) {
	url := configServer(t, &config.Bundle{
		Config: config.Fragments{EnterpriseManaged: []config.Fragment{
			{ID: "cfg-1", Name: "org", Contents: "model = \"gpt-6-mini\"\n"},
		}},
		Requirements: config.Fragments{EnterpriseManaged: []config.Fragment{
			{ID: "req-1", Name: "org", Contents: "allowed_models = [\"gpt-6-mini\", \"gpt-6-luna\"]\n"},
		}},
	})
	for _, tt := range []struct {
		args  []string
		model string
		warn  string
	}{
		{nil, "gpt-6-mini", ""},
		{[]string{"-m", "gpt-6-luna"}, "gpt-6-luna", ""},
		{[]string{"-m", "gpt-6.2-sol"}, "gpt-6-mini", `model = "gpt-6.2-sol" (flags) is not allowed by allowed_models = ["gpt-6-mini", "gpt-6-luna"] (requirements, cloud org (req-1)). Using "gpt-6-mini".`},
	} {
		configHome(t, "", "")
		requirements(t, "[config_server]\nbase_url = \""+url+"\"\n")
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		workDir(t)
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"exec"}, tt.args...), "说好"), &stdout, &stderr); code != 0 {
			t.Fatalf("%q: exit code = %d, stderr: %s", tt.args, code, stderr.String())
		}
		if got := m.Prompts()[0].Model; got != tt.model {
			t.Errorf("%q: model %s, want %s", tt.args, got, tt.model)
		}
		if tt.warn != "" && !strings.Contains(stderr.String(), tt.warn) {
			t.Errorf("%q: stderr is missing %q:\n%s", tt.args, tt.warn, stderr.String())
		}
	}

	configHome(t, "", "")
	down := configServer(t, nil)
	req := requirements(t, "[config_server]\nbase_url = \""+down+"\"\n")
	m := modeltest.New(t) // no request may reach it
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 1 {
		t.Fatalf("server down: exit code = %d, want 1", code)
	}
	want := "kcodex: " + req + " names the config server " + down + ", whose config could not be loaded: 503 Service Unavailable. kcodex does not start without it\n"
	if stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}
