// Package osstest is a fake Ollama: a server on a local port that answers
// the way Ollama v0.40.18 does, word for word, so that kcodex's checks
// run against it with no Ollama installed, and a real one that happens
// to be running is never asked anything. Lesson 28.
//
// Codex fakes Ollama the same way, with wiremock servers in its tests
// (ollama/src/client.rs, lib.rs).
package osstest

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
)

// OllamaConfig says how the fake answers.
type OllamaConfig struct {
	// Version is what GET /api/version says: "0.40.18". "": that path is
	// not found, as on a server that is no Ollama.
	Version string
	// Models are the models it has: GET /api/tags lists them.
	Models []string
	// API answers POST /v1/responses: an apitest.Server, the Responses
	// API. nil: 404 page not found, as an Ollama before the Responses API
	// answers.
	API http.Handler
}

// Ollama is the fake. Make one with NewOllama.
type Ollama struct {
	srv *httptest.Server
	api http.Handler

	mu       sync.Mutex
	version  string
	models   []string
	requests []string
}

// NewOllama starts a fake Ollama, and stops it when the test ends. Where
// no port may be opened (apitest.NoNetwork), it skips the test.
func NewOllama(t testing.TB, c OllamaConfig) *Ollama {
	t.Helper()
	o := &Ollama{api: c.API, version: c.Version, models: slices.Clone(c.Models)}
	o.srv = serve(t, o)
	return o
}

// serve starts h on a local port, and stops it when the test ends.
func serve(t testing.TB, h http.Handler) *httptest.Server {
	t.Helper()
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skipf("osstest: %s is set: no local port to listen on", apitest.NoNetwork)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("osstest: %v (where no port may be opened, set %s=1 to skip)", err, apitest.NoNetwork)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: h}}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// URL is the address of its Responses API, as a provider's base_url has
// it: http://127.0.0.1:PORT/v1.
func (o *Ollama) URL() string { return o.srv.URL + "/v1" }

// Root is its address without /v1, as Ollama's own API has it.
func (o *Ollama) Root() string { return o.srv.URL }

// Requests are the requests it got, oldest first: "GET /api/tags".
func (o *Ollama) Requests() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.requests)
}

// Models are the models it has now.
func (o *Ollama) Models() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.models)
}

// ServeHTTP answers as Ollama does: its own API at the root, the OpenAI
// one under /v1; anything else is gin's 404 page not found.
func (o *Ollama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	o.requests = append(o.requests, r.Method+" "+r.URL.Path)
	version, models := o.version, slices.Clone(o.models)
	o.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /", "HEAD /":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("Ollama is running"))
	case "GET /api/version":
		if version == "" {
			notFound(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"version": version})
	case "GET /api/tags":
		writeJSON(w, http.StatusOK, map[string]any{"models": tags(models)})
	case "GET /v1/models":
		data := []map[string]any{}
		for _, m := range models {
			data = append(data, map[string]any{"id": m, "object": "model", "created": modified.Unix(), "owned_by": "library"})
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	case "POST /v1/responses":
		if o.api == nil {
			notFound(w)
			return
		}
		o.api.ServeHTTP(w, r)
	default:
		notFound(w)
	}
}

// modified is when the fake's models were pulled, for /api/tags.
var modified = time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)

// tags is /api/tags's list: one entry per model, the fields Ollama sends
// (api.ListModelResponse), with made-up sizes and digests.
func tags(models []string) []map[string]any {
	out := []map[string]any{}
	for _, m := range models {
		out = append(out, map[string]any{
			"name": m, "model": m, "modified_at": modified.Format(time.RFC3339), "size": 13780173839,
			"digest": "e95023cf3b7bcd1ee9e4ad2e1d5ab1d7a5bc0e5e2f4b5a9d1d5c8a7f2e3b4c5d",
			"details": map[string]any{"parent_model": "", "format": "gguf", "family": "gptoss",
				"families": []string{"gptoss"}, "parameter_size": "20.9B", "quantization_level": "MXFP4"},
		})
	}
	return out
}

// notFound is gin's answer to a path it has no route for: text, not JSON.
func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("404 page not found"))
}

// writeJSON writes v as a JSON reply with status code.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Closed is the address of a server that is not running, as a base_url
// has it: a port that was free a moment ago and has nobody listening on
// it now. A connection to it is refused at once.
func Closed(t testing.TB) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("osstest: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return "http://" + addr + "/v1"
}
