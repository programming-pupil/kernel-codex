package oss_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/oss"
	"github.com/programming-pupil/kernel-codex/oss/osstest"
)

// TestOllamaProbe: the probe asks /api/tags, or /v1/models when the
// address ends in /v1, as the provider's base_url does.
func TestOllamaProbe(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		base func(*osstest.Ollama) string
		want string
	}{
		{(*osstest.Ollama).URL, "GET /v1/models"},
		{func(o *osstest.Ollama) string { return o.URL() + "/" }, "GET /v1/models"},
		{(*osstest.Ollama).Root, "GET /api/tags"},
	} {
		fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18"})
		if err := oss.NewOllama(c.base(fake), nil).Probe(ctx); err != nil {
			t.Fatal(err)
		}
		if got := fake.Requests(); !slices.Equal(got, []string{c.want}) {
			t.Errorf("%s: asked %q, want %q", c.base(fake), got, c.want)
		}
	}
}

// TestOllamaNotRunning: no server, or one that answers with an error, is
// the same error, in Codex's words, which say how to start Ollama.
func TestOllamaNotRunning(t *testing.T) {
	ctx := context.Background()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failing.Close()
	for _, base := range []string{osstest.Closed(t), failing.URL + "/v1"} {
		err := oss.NewOllama(base, nil).Probe(ctx)
		if !errors.Is(err, oss.ErrOllamaNotRunning) {
			t.Errorf("%s: %v", base, err)
		}
	}
	want := "no running Ollama server detected. Start it with: `ollama serve` (after installing). " +
		"Install instructions: https://github.com/ollama/ollama?tab=readme-ov-file#ollama"
	if got := oss.ErrOllamaNotRunning.Error(); got != want {
		t.Errorf("error:\n%s\nwant Codex's, no capital first:\n%s", got, want)
	}
}

// TestOllamaProbeStopped: a probe whose context ends says so, not that
// Ollama is not running.
func TestOllamaProbeStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fake := osstest.NewOllama(t, osstest.OllamaConfig{})
	if err := oss.NewOllama(fake.URL(), nil).Probe(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Probe: %v, want context.Canceled", err)
	}
}

// TestOllamaCheckVersion: too old is an error, in Codex's words; new
// enough, 0.0.0, or a version that cannot be read, lets it go. Each asks
// /api/version once.
func TestOllamaCheckVersion(t *testing.T) {
	ctx := context.Background()
	for version, want := range map[string]string{
		"0.13.3":     "Ollama 0.13.3 is too old. kcodex requires Ollama 0.13.4 or newer",
		"0.9.0":      "Ollama 0.9.0 is too old. kcodex requires Ollama 0.13.4 or newer",
		"0.13.4-rc0": "Ollama 0.13.4-rc0 is too old. kcodex requires Ollama 0.13.4 or newer",
		"0.13.4":     "",
		"v0.40.18":   "",
		"0.0.0":      "",
		"":           "", // no /api/version: 404
		"latest":     "", // not a version
	} {
		fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: version})
		err := oss.NewOllama(fake.URL(), nil).CheckVersion(ctx)
		if got := errText(err); got != want {
			t.Errorf("version %q: %q, want %q", version, got, want)
		}
		if got := fake.Requests(); !slices.Equal(got, []string{"GET /api/version"}) {
			t.Errorf("version %q: asked %q", version, got)
		}
	}
}

// TestOllamaVersionGone: a server that went away between the probe and
// the version is an error, not a version let go.
func TestOllamaVersionGone(t *testing.T) {
	err := oss.NewOllama(osstest.Closed(t), nil).CheckVersion(context.Background())
	if err == nil || !strings.HasPrefix(err.Error(), "ask Ollama its version: ") {
		t.Errorf("CheckVersion: %v", err)
	}
}

// TestOllamaReady: there, then new enough, in that order; a server too
// old is stopped there.
func TestOllamaReady(t *testing.T) {
	ctx := context.Background()
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{oss.DefaultOllamaModel}})
	if err := oss.NewOllama(fake.URL(), nil).Ready(ctx, oss.DefaultOllamaModel); err != nil {
		t.Fatal(err)
	}
	if got := fake.Requests(); !slices.Equal(got[:2], []string{"GET /v1/models", "GET /api/version"}) {
		t.Errorf("asked %q", got)
	}
	old := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.12.0"})
	if err := oss.NewOllama(old.URL(), nil).Ready(ctx, oss.DefaultOllamaModel); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Errorf("Ready on 0.12.0: %v", err)
	}
	if err := oss.NewOllama(osstest.Closed(t), nil).Ready(ctx, oss.DefaultOllamaModel); !errors.Is(err, oss.ErrOllamaNotRunning) {
		t.Errorf("Ready with no server: %v", err)
	}
}

// errText is err's message, or "" for none.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
