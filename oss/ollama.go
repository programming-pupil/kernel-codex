package oss

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrOllamaNotRunning is what a server that does not answer, or answers
// with an error, gets: Codex's words (OLLAMA_CONNECTION_ERROR), which say
// what to do, as Go writes an error: no capital first.
var ErrOllamaNotRunning = errors.New("no running Ollama server detected. Start it with: `ollama serve` (after installing). " +
	"Install instructions: https://github.com/ollama/ollama?tab=readme-ov-file#ollama")

// Ollama is a client of an Ollama server. Its own API is under the root
// of its address (/api/tags, /api/version, /api/pull); the Responses API,
// which the session talks to, under /v1. Codex's OllamaClient
// (ollama/src/client.rs). Lesson 28.
type Ollama struct {
	// root is the server's address without /v1: http://localhost:11434.
	root string
	// compat is set when the provider's address ends in /v1, the OpenAI
	// API's: the probe asks /v1/models, which any server speaking that
	// API answers, Ollama or not.
	compat bool
	http   *http.Client
}

// NewOllama is a client of the server whose Responses API is at baseURL,
// "http://localhost:11434/v1". hc nil: a client that waits ConnectTimeout
// to connect.
func NewOllama(baseURL string, hc *http.Client) *Ollama {
	base := strings.TrimRight(baseURL, "/")
	o := &Ollama{root: base, http: hc}
	if root, ok := strings.CutSuffix(base, "/v1"); ok {
		o.root, o.compat = root, true
	}
	if o.http == nil {
		o.http = newHTTPClient()
	}
	return o
}

// Probe says whether the server is there: ErrOllamaNotRunning if it
// cannot be reached, or answers with an error. It asks /v1/models if the
// address ends in /v1, else /api/tags, as Codex does (probe_server).
func (o *Ollama) Probe(ctx context.Context) error {
	path := "/api/tags"
	if o.compat {
		path = "/v1/models"
	}
	resp, err := o.get(ctx, path)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrOllamaNotRunning
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return ErrOllamaNotRunning
	}
	return nil
}

// Version is what the server says its version is, from /api/version; ok
// false if it says nothing kcodex can read: an error status, no
// "version", or no version (ParseVersion). Only a server that cannot be
// reached is an error. Codex's fetch_version, which lets the same go.
func (o *Ollama) Version(ctx context.Context) (v Version, ok bool, err error) {
	resp, err := o.get(ctx, "/api/version")
	if err != nil {
		return Version{}, false, err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return Version{}, false, nil
	}
	var body struct {
		Version *string `json:"version"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil || body.Version == nil {
		return Version{}, false, nil
	}
	v, err = ParseVersion(*body.Version)
	return v, err == nil, nil
}

// CheckVersion says whether the server is too old for the Responses API:
// Codex's words (ensure_responses_supported), with kcodex for Codex and
// no period last. A version it cannot read lets it go: the requests will
// tell.
func (o *Ollama) CheckVersion(ctx context.Context) error {
	v, ok, err := o.Version(ctx)
	if err != nil {
		return fmt.Errorf("ask Ollama its version: %w", err)
	}
	if ok && !SupportsResponses(v) {
		return fmt.Errorf("Ollama %s is too old. kcodex requires Ollama %s or newer", v, MinOllama)
	}
	return nil
}

// Ready gets the server ready for the session's requests: it is there,
// and new enough. The order is Codex's (ensure_oss_provider_ready).
func (o *Ollama) Ready(ctx context.Context, model string) error {
	if err := o.Probe(ctx); err != nil {
		return err
	}
	return o.CheckVersion(ctx)
}

// get sends GET root+path.
func (o *Ollama) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.root+path, nil)
	if err != nil {
		return nil, err
	}
	return o.http.Do(req)
}

// drain reads what is left of a reply and closes it, so its connection
// can be used again.
func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	_ = resp.Body.Close()
}
