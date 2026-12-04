package oss

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// ErrLMStudioNotRunning is what a server that does not answer gets:
// Codex's words (LMSTUDIO_CONNECTION_ERROR), no period last.
var ErrLMStudioNotRunning = errors.New("LM Studio is not responding. Install from https://lmstudio.ai/download and run 'lms server start'")

// ErrNoLMS is what a download gets when lms, LM Studio's command line,
// is nowhere to be found: Codex's words.
var ErrNoLMS = errors.New("LM Studio not found. Please install LM Studio from https://lmstudio.ai/")

// LMStudio is a client of an LM Studio server, and of lms, its command
// line, which downloads models: the OpenAI API at /v1 has no download.
// (LM Studio's own REST API has one; Codex uses lms, and so does this.)
// Codex's LMStudioClient (lmstudio/src/client.rs). Lesson 28.
type LMStudio struct {
	// base is the address of its OpenAI API: http://localhost:1234/v1.
	base string
	http *http.Client
	// LookPath finds a program in $PATH: exec.LookPath, or a test's.
	LookPath func(file string) (string, error)
	// Home is the user's home folder: lms is in ~/.lmstudio/bin when it
	// is not in $PATH. "": none.
	Home string
}

// NewLMStudio is a client of the server whose OpenAI API is at baseURL,
// "http://localhost:1234/v1". hc nil: a client that waits ConnectTimeout
// to connect.
func NewLMStudio(baseURL string, hc *http.Client) *LMStudio {
	if hc == nil {
		hc = newHTTPClient()
	}
	return &LMStudio{base: strings.TrimRight(baseURL, "/"), http: hc, LookPath: exec.LookPath}
}

// Probe says whether the server is there: GET /models.
func (l *LMStudio) Probe(ctx context.Context) error {
	resp, err := l.do(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrLMStudioNotRunning
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("server returned error: %s: %w", resp.Status, ErrLMStudioNotRunning)
	}
	return nil
}

// Models are the models the server has, by id: GET /models.
func (l *LMStudio) Models(ctx context.Context) ([]string, error) {
	resp, err := l.do(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("failed to fetch models: %s", resp.Status)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	var ids []string
	for _, m := range body.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// LMS is where lms is: in $PATH, else in ~/.lmstudio/bin, as Codex looks
// (find_lms); ErrNoLMS if neither.
func (l *LMStudio) LMS() (string, error) {
	if l.LookPath != nil {
		if path, err := l.LookPath("lms"); err == nil {
			return path, nil
		}
	}
	if l.Home != "" {
		name := "lms"
		if runtime.GOOS == "windows" {
			name = "lms.exe"
		}
		path := filepath.Join(l.Home, ".lmstudio", "bin", name)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", ErrNoLMS
}

// Download has lms download model: lms get --yes MODEL, Codex's command.
// What lms prints goes to out: the program's stderr, for its stdout is
// the answer's. Codex lets it write to its own stdout, and drops what
// it writes to stderr; here a failure says it.
func (l *LMStudio) Download(ctx context.Context, model string, out io.Writer) error {
	lms, err := l.LMS()
	if err != nil {
		return err
	}
	if out == nil {
		out = io.Discard
	}
	_, _ = fmt.Fprintf(out, "kcodex: downloading %s into LM Studio: lms get --yes %s\n", model, model)
	cmd := exec.CommandContext(ctx, lms, "get", "--yes", model)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &limited{w: &stderr, n: 4096}
	cmd.WaitDelay = time.Second // a child left holding the output
	switch err := cmd.Run(); {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, new(*exec.ExitError)):
		msg := fmt.Sprintf("model download failed with exit code: %d", cmd.ProcessState.ExitCode())
		if said := strings.TrimSpace(stderr.String()); said != "" {
			msg += ": " + said
		}
		return errors.New(msg)
	case err != nil:
		return fmt.Errorf("failed to execute '%s get --yes %s': %w", lms, model, err)
	}
	return nil
}

// limited writes the first n bytes to w, and lets the rest go.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k, _ := l.w.Write(p[:min(len(p), l.n)])
		l.n -= k
	}
	return len(p), nil
}

// Load has the server load model into memory: a request for 1 token, with
// nothing to say, as Codex sends (load_model). The session's first
// request then finds it loaded, or loading.
func (l *LMStudio) Load(ctx context.Context, model string) error {
	body, _ := json.Marshal(map[string]any{"model": model, "input": "", "max_output_tokens": 1})
	resp, err := l.do(ctx, http.MethodPost, "/responses", body)
	if err != nil {
		return err
	}
	defer drain(resp)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("failed to load model: %s", resp.Status)
	}
	return nil
}

// Ready gets the server ready for the session's requests, as Codex does
// (ensure_oss_ready in lmstudio/src/lib.rs): it is there; it has the
// model, else lms downloads it. Models it cannot list stop nothing: a
// warning to report. Loading the model is Load's, which the caller runs
// alongside the session.
func (l *LMStudio) Ready(ctx context.Context, model string, report Report) error {
	if err := l.Probe(ctx); err != nil {
		return err
	}
	models, err := l.Models(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		report.Warn(fmt.Sprintf("could not list LM Studio's models (%v): not downloading %s", err, model))
		return nil
	}
	if slices.Contains(models, model) {
		return nil
	}
	return l.Download(ctx, model, report.Output())
}

// do sends a request to base+path, a JSON body if any.
func (l *LMStudio) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, l.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return l.http.Do(req)
}
