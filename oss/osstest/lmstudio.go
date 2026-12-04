package osstest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// LMStudioConfig says how the fake LM Studio answers.
type LMStudioConfig struct {
	// Models are the models it has: GET /v1/models lists them.
	Models []string
	// API answers the session's POST /v1/responses: an apitest.Server.
	// A load, a request for 1 token with no input, the fake answers
	// itself. nil: 404.
	API http.Handler
}

// LMStudio is a fake LM Studio: its OpenAI API under /v1, the paths
// kcodex asks; anything else is a 404 of the fake's own. Make one with
// NewLMStudio.
type LMStudio struct {
	srv *httptest.Server
	api http.Handler

	mu       sync.Mutex
	models   []string
	loads    []string
	requests []string
}

// NewLMStudio starts a fake LM Studio, and stops it when the test ends.
func NewLMStudio(t testing.TB, c LMStudioConfig) *LMStudio {
	t.Helper()
	l := &LMStudio{api: c.API, models: slices.Clone(c.Models)}
	l.srv = serve(t, l)
	return l
}

// URL is the address of its OpenAI API, as a provider's base_url has it.
func (l *LMStudio) URL() string { return l.srv.URL + "/v1" }

// Requests are the requests it got, oldest first: "GET /v1/models".
func (l *LMStudio) Requests() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.requests)
}

// Loads are the models it was asked to load, oldest first.
func (l *LMStudio) Loads() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.loads)
}

// ServeHTTP answers GET /v1/models and POST /v1/responses.
func (l *LMStudio) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.requests = append(l.requests, r.Method+" "+r.URL.Path)
	models := slices.Clone(l.models)
	l.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/models":
		data := []map[string]any{}
		for _, m := range models {
			data = append(data, map[string]any{"id": m, "object": "model", "owned_by": "organization_owner"})
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": data, "object": "list"})
	case "POST /v1/responses":
		var req struct {
			Model           string          `json:"model"`
			Input           json.RawMessage `json:"input"`
			MaxOutputTokens int             `json:"max_output_tokens"`
		}
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &req) == nil && string(req.Input) == `""` && req.MaxOutputTokens == 1 {
			l.mu.Lock()
			l.loads = append(l.loads, req.Model)
			l.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"id": "resp_load", "object": "response", "status": "completed", "model": req.Model})
			return
		}
		if l.api == nil {
			http.NotFound(w, r)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		l.api.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// LMS writes a fake lms into a folder of its own: a script that notes its
// arguments in lms.log, prints stdout to its stdout and stderr to its
// stderr, and exits with code. It returns the folder, to put in $PATH or
// as ~/.lmstudio/bin, and its runs so far, one line of arguments each.
func LMS(t testing.TB, code int, stdout, stderr string) (dir string, runs func() []string) {
	t.Helper()
	dir = t.TempDir()
	log := filepath.Join(dir, "lms.log")
	script := "#!/bin/sh\n" + // builtins only: $PATH may have this folder alone
		`echo "$*" >> ` + quote(log) + "\n" +
		"printf '%s' " + quote(stdout) + "\n" +
		"printf '%s' " + quote(stderr) + " >&2\n" +
		"exit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "lms"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, func() []string {
		b, err := os.ReadFile(log)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	}
}

// quote is s in single quotes, for sh.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
