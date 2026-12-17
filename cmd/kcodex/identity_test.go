package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecIdentity: every request exec sends says it is kcodex's, which
// version, on which system, from which terminal: the config server's GET
// and the model's POST alike. Lesson 30.
func TestExecIdentity(t *testing.T) {
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skip("no port may be opened here")
	}
	var mu sync.Mutex
	var fetched http.Header
	cfg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fetched = r.Header.Clone()
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(&config.Bundle{})
	}))
	defer cfg.Close()
	api := apitest.New(t, modeltest.Answer("好。"))
	httpEnv(t, nil)
	configHome(t, `openai_base_url = "`+api.URL()+`"`, "")
	requirements(t, "[config_server]\nbase_url = \""+cfg.URL+"\"\n")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "test-key-1")
	t.Setenv("TERM_PROGRAM", "iTerm.app")
	t.Setenv("TERM_PROGRAM_VERSION", "3.5.0")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 || stdout.String() != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, &stdout, &stderr)
	}
	mu.Lock()
	defer mu.Unlock()
	head, tail := "kcodex/"+version+" (", "; "+runtime.GOARCH+") iTerm.app/3.5.0"
	for name, h := range map[string]http.Header{"config server": fetched, "model": api.Requests()[0].Header} {
		if o, ua := h.Get(httpclient.OriginatorHeader), h.Get("User-Agent"); o != "kcodex" ||
			!strings.HasPrefix(ua, head) || !strings.HasSuffix(ua, tail) {
			t.Errorf("%s: originator %q, User-Agent %q", name, o, ua)
		}
	}
}

// TestExecInstallationID: the first exec writes an installation id into
// the kcodex home, readable by all, writable by its owner; every request
// carries it, and the next exec, in the same home, sends the same.
// Lesson 30.
func TestExecInstallationID(t *testing.T) {
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skip("no port may be opened here")
	}
	api := apitest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	httpEnv(t, nil)
	home := configHome(t, `openai_base_url = "`+api.URL()+`"`, "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "test-key-1")
	workDir(t)
	for _, prompt := range []string{"说一", "说二"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"exec", prompt}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d, stderr: %s", code, &stderr)
		}
	}
	path := filepath.Join(home, config.InstallationIDFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(data))
	if !ids.Valid(id) {
		t.Fatalf("installation id %q", id)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("installation id file: %v %v, want -rw-r--r--", fi.Mode(), err)
	}
	reqs := api.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	for i, r := range reqs {
		if got := r.ClientMetadata[codexapi.InstallationIDKey]; got != id {
			t.Errorf("request %d: installation id %q, want %q", i+1, got, id)
		}
	}
	if a, b := reqs[0].ClientMetadata["session_id"], reqs[1].ClientMetadata["session_id"]; a == b {
		t.Errorf("two runs, one session id %q", a)
	}
}

// TestExecMetadata: responses_api_metadata in config.toml goes with each
// request, in the turn's metadata; a key kcodex sends itself stops exec
// before any request, saying where it was set. Lesson 30.
func TestExecMetadata(t *testing.T) {
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skip("no port may be opened here")
	}
	api := apitest.New(t, modeltest.Answer("好。"))
	httpEnv(t, nil)
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "test-key-1")
	workDir(t)
	base := `openai_base_url = "` + api.URL() + `"` + "\n[responses_api_metadata]\n"
	configHome(t, base+`team = "kernel"`+"\n", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, &stderr)
	}
	turn := api.Requests()[0].ClientMetadata[codexapi.TurnMetadataHeader]
	if !strings.HasSuffix(turn, `"request_kind":"turn","team":"kernel"}`) {
		t.Errorf("turn metadata %s", turn)
	}

	home := configHome(t, base+`team = "kernel"`+"\n"+`turn_id = "7"`+"\n", "")
	stdout.Reset()
	stderr.Reset()
	code := run([]string{"exec", "说好"}, &stdout, &stderr)
	real, err := filepath.EvalSymlinks(home) // KCODEX_HOME is taken at its real path
	if err != nil {
		t.Fatal(err)
	}
	want := `kcodex: config: responses_api_metadata.turn_id = "7" (user ` + filepath.Join(real, "config.toml") + `): kcodex sends this key itself`
	if code != 1 || !strings.Contains(stderr.String(), want) {
		t.Errorf("exit %d, stderr: %s\nwant %s", code, &stderr, want)
	}
	if n := len(api.Requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}
