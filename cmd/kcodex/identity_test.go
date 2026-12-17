package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/httpclient"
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
