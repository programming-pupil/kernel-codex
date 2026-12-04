package oss_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/oss"
	"github.com/programming-pupil/kernel-codex/oss/osstest"
)

// lmstudio is a client of base that finds lms in dir only, nowhere else:
// not the $PATH of the machine the tests run on.
func lmstudio(base, dir string) *oss.LMStudio {
	l := oss.NewLMStudio(base, nil)
	l.LookPath = func(file string) (string, error) {
		path := filepath.Join(dir, file)
		if dir == "" {
			return "", errors.New("not found")
		}
		if _, err := os.Stat(path); err != nil {
			return "", err
		}
		return path, nil
	}
	return l
}

// TestLMStudioProbe: there, or not, in Codex's words; an error status
// says which.
func TestLMStudioProbe(t *testing.T) {
	ctx := context.Background()
	fake := osstest.NewLMStudio(t, osstest.LMStudioConfig{})
	if err := lmstudio(fake.URL(), "").Probe(ctx); err != nil {
		t.Fatal(err)
	}
	err := lmstudio(osstest.Closed(t), "").Probe(ctx)
	if got, want := errText(err), "LM Studio is not responding. Install from https://lmstudio.ai/download and run 'lms server start'"; got != want {
		t.Errorf("no server: %q, want %q", got, want)
	}
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failing.Close()
	err = lmstudio(failing.URL+"/v1", "").Probe(ctx)
	if !errors.Is(err, oss.ErrLMStudioNotRunning) || !strings.HasPrefix(err.Error(), "server returned error: 500 Internal Server Error: ") {
		t.Errorf("500: %v", err)
	}
}

// TestLMStudioReady: a model the server has is neither downloaded nor
// loaded by Ready; it asks /v1/models twice, to probe and to list, as
// Codex does.
func TestLMStudioReady(t *testing.T) {
	fake := osstest.NewLMStudio(t, osstest.LMStudioConfig{Models: []string{oss.DefaultLMStudioModel}})
	dir, runs := osstest.LMS(t, 0, "", "")
	var r report
	if err := lmstudio(fake.URL(), dir).Ready(context.Background(), oss.DefaultLMStudioModel, &r); err != nil {
		t.Fatal(err)
	}
	if got := fake.Requests(); !slices.Equal(got, []string{"GET /v1/models", "GET /v1/models"}) || runs() != nil || r.output.Len() != 0 {
		t.Errorf("requests %q, lms runs %q, output %q", got, runs(), r.output.String())
	}
}

// TestLMStudioDownloads: a model the server has not got, lms downloads:
// lms get --yes MODEL, and what it prints goes to the report's output.
func TestLMStudioDownloads(t *testing.T) {
	fake := osstest.NewLMStudio(t, osstest.LMStudioConfig{Models: []string{"qwen/qwen3-8b"}})
	dir, runs := osstest.LMS(t, 0, "Downloading openai/gpt-oss-20b... done\n", "a warning lms writes to stderr\n")
	var r report
	if err := lmstudio(fake.URL(), dir).Ready(context.Background(), oss.DefaultLMStudioModel, &r); err != nil {
		t.Fatal(err)
	}
	if got := runs(); !slices.Equal(got, []string{"get --yes openai/gpt-oss-20b"}) {
		t.Errorf("lms runs %q", got)
	}
	want := "kcodex: downloading openai/gpt-oss-20b into LM Studio: lms get --yes openai/gpt-oss-20b\n" +
		"Downloading openai/gpt-oss-20b... done\n"
	if got := r.output.String(); got != want {
		t.Errorf("output:\n%q\nwant:\n%q", got, want)
	}
}

// TestLMStudioFindLMS: lms is looked for in $PATH, then in
// ~/.lmstudio/bin; neither is an error in Codex's words.
func TestLMStudioFindLMS(t *testing.T) {
	inPath, _ := osstest.LMS(t, 0, "", "")
	home := t.TempDir()
	bin := filepath.Join(home, ".lmstudio", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	inHome, _ := osstest.LMS(t, 0, "", "")
	if err := os.Rename(filepath.Join(inHome, "lms"), filepath.Join(bin, "lms")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, home, want string
	}{
		{inPath, home, filepath.Join(inPath, "lms")},
		{"", home, filepath.Join(bin, "lms")},
		{"", t.TempDir(), ""},
		{"", "", ""},
	} {
		l := lmstudio("http://localhost:1234/v1", c.path)
		l.Home = c.home
		got, err := l.LMS()
		if got != c.want || (c.want == "") != errors.Is(err, oss.ErrNoLMS) {
			t.Errorf("$PATH %q, home %q: %q, %v; want %q", c.path, c.home, got, err, c.want)
		}
	}
	if got, want := oss.ErrNoLMS.Error(), "LM Studio not found. Please install LM Studio from https://lmstudio.ai/"; got != want {
		t.Errorf("%q, want Codex's %q", got, want)
	}
}

// TestLMStudioDownloadFails: lms failing is an error that says its exit
// code, as Codex's, and what it wrote to stderr, which Codex drops.
func TestLMStudioDownloadFails(t *testing.T) {
	fake := osstest.NewLMStudio(t, osstest.LMStudioConfig{})
	dir, _ := osstest.LMS(t, 3, "", "No model found for openai/gpt-oss-21b\n")
	err := lmstudio(fake.URL(), dir).Ready(context.Background(), "openai/gpt-oss-21b", &report{})
	if got, want := errText(err), "model download failed with exit code: 3: No model found for openai/gpt-oss-21b"; got != want {
		t.Errorf("Ready: %q, want %q", got, want)
	}
	err = lmstudio(fake.URL(), "").Ready(context.Background(), "openai/gpt-oss-21b", &report{})
	if !errors.Is(err, oss.ErrNoLMS) {
		t.Errorf("Ready with no lms: %v", err)
	}
}

// TestLMStudioCannotList: models that cannot be listed stop nothing: a
// warning, no download.
func TestLMStudioCannotList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	dir, runs := osstest.LMS(t, 0, "", "")
	var r report
	if err := lmstudio(srv.URL+"/v1", dir).Ready(context.Background(), oss.DefaultLMStudioModel, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.warnings) != 1 || !strings.HasPrefix(r.warnings[0], "could not list LM Studio's models (failed to fetch models: ") ||
		!strings.HasSuffix(r.warnings[0], "): not downloading openai/gpt-oss-20b") || runs() != nil {
		t.Errorf("warnings %q, lms runs %q", r.warnings, runs())
	}
}

// TestLMStudioLoad: a load is a request for 1 token with no input, as
// Codex sends.
func TestLMStudioLoad(t *testing.T) {
	fake := osstest.NewLMStudio(t, osstest.LMStudioConfig{Models: []string{oss.DefaultLMStudioModel}})
	if err := lmstudio(fake.URL(), "").Load(context.Background(), oss.DefaultLMStudioModel); err != nil {
		t.Fatal(err)
	}
	if got := fake.Loads(); !slices.Equal(got, []string{oss.DefaultLMStudioModel}) {
		t.Errorf("loads %q", got)
	}
}
