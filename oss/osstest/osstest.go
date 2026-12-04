// Package osstest is a fake Ollama: a server on a local port that answers
// the way Ollama v0.40.18 does, word for word, so that kcodex's checks
// run against it with no Ollama installed, and a real one that happens
// to be running is never asked anything. Lesson 28.
//
// It has a fake LM Studio too, and a fake lms, its command line, which
// downloads: LM Studio's code is not public, so these answer the paths
// kcodex asks, as its docs and Codex's tests have them, and no more.
//
// Codex fakes both the same way, with wiremock servers in its tests
// (ollama/src/client.rs, lib.rs; lmstudio/src/client.rs).
package osstest

import (
	"cmp"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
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
	// Pull answers POST /api/pull for a model: what it streams. nil:
	// PullLines(GPTOSS20B...) for any model. A pull that streams
	// "success" adds the model to Models.
	Pull func(model string) PullScript
}

// PullScript is how the fake answers a pull.
type PullScript struct {
	// Status, if not 0 or 200, is the status of a pull refused before it
	// starts, with Error as Ollama sends it: {"error": "…"}, a 500 for
	// most.
	Status int
	Error  string
	// Lines are the lines it streams, one JSON object each, flushed one
	// by one, Delay apart.
	Lines []string
	Delay time.Duration
	// Cut, if set, hangs up after the lines: the connection breaks, as
	// when Ollama is stopped mid-pull.
	Cut bool
}

// Layer is one blob of a model, as a pull reports it.
type Layer struct {
	// Digest is its sha256: "sha256:" and 64 hex digits.
	Digest string
	// Size is its size in bytes.
	Size int64
	// Have is how much of it is here already: a pull stopped before, and
	// resumed. All of it: a layer another model shares.
	Have int64
}

// GPTOSS20B are made-up layers the size of gpt-oss:20b's: the weights,
// then the template, the license, the parameters. Digests and sizes are
// not the real ones.
var GPTOSS20B = []Layer{
	{Digest: "sha256:b112e727c6f18875636c56a779790a590d705aec9e1c0eb5a97d51fc2a778583", Size: 13_780_154_624},
	{Digest: "sha256:fa6710a93d78da62641e192361344be7a8c0a1c3737f139cf89f20ce1626b99c", Size: 7_240},
	{Digest: "sha256:f60356777647e927149cbd4c0ec1314a90caba9400ad205ddc4ce47ed001c2d6", Size: 11_353},
	{Digest: "sha256:d8ba2f9a17b3bbdeb5690efaa409b3fcb0b56296a777c7a69c78aa33bbddf182", Size: 18},
}

// PullLines are the lines Ollama v0.40.18 streams for a pull that works
// (PullModel in server/images.go): "pulling manifest"; each layer as it
// comes, a quarter at a time, from what is here already; then verifying,
// writing the manifest, success. A line leaves out a 0, as Ollama's do.
func PullLines(layers ...Layer) []string {
	lines := []string{line(progress{Status: "pulling manifest"})}
	for _, l := range layers {
		steps := []int64{l.Have}
		for q := int64(1); q <= 4; q++ {
			if c := l.Size * q / 4; c > l.Have {
				steps = append(steps, c)
			}
		}
		for _, c := range steps {
			lines = append(lines, line(progress{Status: "pulling " + l.Digest[7:19], Digest: l.Digest, Total: l.Size, Completed: c}))
		}
	}
	for _, s := range []string{"verifying sha256 digest", "writing manifest", "success"} {
		lines = append(lines, line(progress{Status: s}))
	}
	return lines
}

// progress is a line of a pull, as Ollama writes it: api.ProgressResponse,
// its fields in its order, a 0 left out.
type progress struct {
	Status    string `json:"status"`
	Digest    string `json:"digest,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Completed int64  `json:"completed,omitempty"`
}

// PullNotFound is what Ollama streams for a model the registry does not
// have, a name misspelled: the status, 200, is sent with the first line,
// and the error comes after it.
func PullNotFound() []string {
	return []string{line(progress{Status: "pulling manifest"}),
		line(map[string]any{"error": "pull model manifest: file does not exist"})}
}

// line is v as one line of JSON, without the newline.
func line(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Ollama is the fake. Make one with NewOllama.
type Ollama struct {
	srv  *httptest.Server
	api  http.Handler
	pull func(model string) PullScript

	mu       sync.Mutex
	version  string
	models   []string
	requests []string
}

// NewOllama starts a fake Ollama, and stops it when the test ends. Where
// no port may be opened (apitest.NoNetwork), it skips the test.
func NewOllama(t testing.TB, c OllamaConfig) *Ollama {
	t.Helper()
	o := &Ollama{api: c.API, pull: c.Pull, version: c.Version, models: slices.Clone(c.Models)}
	if o.pull == nil {
		o.pull = func(string) PullScript { return PullScript{Lines: PullLines(GPTOSS20B...)} }
	}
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
	case "POST /api/pull":
		o.servePull(w, r)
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

// servePull answers a pull as its script says, as Ollama's PullHandler
// does: an error before the stream starts is a JSON reply with its
// status; after, a line of the stream.
func (o *Ollama) servePull(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing request body"})
		return
	}
	model := cmp.Or(req.Model, req.Name)
	s := o.pull(model)
	if s.Status != 0 && s.Status != http.StatusOK {
		writeJSON(w, s.Status, map[string]string{"error": s.Error})
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flusher, _ := w.(http.Flusher)
	for i, l := range s.Lines {
		if i > 0 && s.Delay > 0 {
			select {
			case <-time.After(s.Delay):
			case <-r.Context().Done(): // the client went away
				return
			}
		}
		_, _ = w.Write([]byte(l + "\n"))
		if flusher != nil {
			flusher.Flush()
		}
		if strings.Contains(l, `"status":"success"`) {
			o.mu.Lock()
			if !slices.Contains(o.models, model) {
				o.models = append(o.models, model)
			}
			o.mu.Unlock()
		}
	}
	if s.Cut {
		panic(http.ErrAbortHandler)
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
// it now. A connection to it is refused at once. Where no port may be
// opened, it skips the test, as NewOllama does.
func Closed(t testing.TB) string {
	t.Helper()
	if os.Getenv(apitest.NoNetwork) != "" {
		t.Skipf("osstest: %s is set: no local port to listen on", apitest.NoNetwork)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("osstest: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return "http://" + addr + "/v1"
}
