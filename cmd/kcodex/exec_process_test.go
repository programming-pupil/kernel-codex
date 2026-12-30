package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain lets the test binary play kcodex: started with
// KCODEX_TEST_MAIN=1, it runs main instead of the tests. The tests below
// start it as a real process, so what they check is what a shell sees:
// real pipes, a real exit status, a real Ctrl+C. Codex's exec tests run
// the codex-exec binary against a local fake server the same way
// (core/tests/common/test_codex_exec.rs).
func TestMain(m *testing.M) {
	if os.Getenv("KCODEX_TEST_MAIN") == "1" {
		// The init functions of the test files ran here too, and one of
		// them swapped stdin for an empty reader: kcodex reads the real one.
		stdin = os.Stdin
		main() // exits
	}
	code := m.Run()
	_ = os.RemoveAll(testHome)
	os.Exit(code)
}

// fakeAPI is a local server that answers the Responses API: the n-th
// request gets the n-th reply. It keeps the bodies of the requests and
// says on arrived when each comes in.
type fakeAPI struct {
	URL     string
	arrived chan struct{}
	mu      sync.Mutex
	bodies  []string
}

func newFakeAPI(t *testing.T, replies ...func(w http.ResponseWriter, r *http.Request)) *fakeAPI {
	t.Helper()
	f := &fakeAPI{arrived: make(chan struct{}, len(replies)+1)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, string(body))
		n := len(f.bodies)
		f.mu.Unlock()
		f.arrived <- struct{}{}
		if n > len(replies) {
			t.Errorf("request %d: the fake has %d replies", n, len(replies))
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		replies[n-1](w, r)
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *fakeAPI) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.bodies...)
}

// sse answers with these events, over SSE.
func sse(events ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range events {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
		}
	}
}

// hang never answers: it holds the request until the client gives up.
func hang(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

// kcodex returns the test binary, set up to run as kcodex with args, in
// a fresh working directory, talking to api.
func kcodex(t *testing.T, api *fakeAPI, args ...string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs Ctrl+C as a signal")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// exec reads where requests go from the config, not from
	// $OPENAI_BASE_URL (Lesson 26): a home of its own says it.
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("openai_base_url = \""+api.URL+"/v1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KCODEX_TEST_MAIN=1", "KCODEX_HOME="+home, "OPENAI_API_KEY=test-key", "NO_COLOR=1")
	return cmd
}

// exitCode is the exit status of a process that ran: 0 for err == nil.
func exitCode(t *testing.T, err error) int {
	t.Helper()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return 0
}

// TestExecProcessPipe: `printf … | kcodex exec "…" | cat`. stdin and
// stdout are pipes: what comes through stdin goes below the question, and
// stdout holds the answer alone.
func TestExecProcessPipe(t *testing.T) {
	api := newFakeAPI(t, sse(sseCreated, sseAnswer, sseDone2))
	cmd := kcodex(t, api, "exec", "降到 1.21 会怎样？")
	cmd.Stdin = strings.NewReader("-go 1.25\n+go 1.21\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if code := exitCode(t, cmd.Run()); code != 0 {
		t.Fatalf("exit status %d; stderr:\n%s", code, stderr.String())
	}
	if got, want := stdout.String(), "不会。\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if !strings.Contains(stderr.String(), "Reading additional input from stdin...") {
		t.Errorf("stderr does not say it reads stdin:\n%s", stderr.String())
	}
	if req := api.requests(); len(req) != 1 || !strings.Contains(req[0], `降到 1.21 会怎样？\n\n\u003cstdin\u003e\n-go 1.25\n+go 1.21\n\u003c/stdin\u003e`) {
		t.Errorf("the request does not carry the prompt and stdin:\n%s", req)
	}
}

// TestExecProcessExitStatus: what a script sees when things go wrong.
func TestExecProcessExitStatus(t *testing.T) {
	limited := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"Rate limit reached for requests.","type":"requests","code":"rate_limit_exceeded"}}`)
	}
	tests := []struct {
		name     string
		args     []string
		stdin    string
		replies  []func(http.ResponseWriter, *http.Request)
		code     int
		requests int
		stderr   string
	}{
		{"no prompt, empty stdin", []string{"exec"}, "", nil, 2, 0, "kcodex: no prompt on stdin: it was empty"},
		{"bad flag", []string{"exec", "-color", "yes", "会吗？"}, "", nil, 2, 0, `-color is auto, always or never, not "yes"`},
		{"rate limited", []string{"exec", "会吗？"}, "", []func(http.ResponseWriter, *http.Request){limited}, 1, 1,
			"ERROR: request 1: HTTP 429 rate_limit_exceeded: Rate limit reached for requests."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newFakeAPI(t, tt.replies...)
			cmd := kcodex(t, api, tt.args...)
			cmd.Stdin = strings.NewReader(tt.stdin)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if code := exitCode(t, cmd.Run()); code != tt.code {
				t.Errorf("exit status %d, want %d", code, tt.code)
			}
			if n := len(api.requests()); n != tt.requests {
				t.Errorf("sent %d requests, want %d", n, tt.requests)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.stderr) {
				t.Errorf("stderr is missing %q:\n%s", tt.stderr, stderr.String())
			}
		})
	}
}

// TestExecProcessCtrlC: Ctrl+C while the model is thinking. kcodex drops
// the request, says the turn was interrupted and exits with 1, at once,
// instead of being killed halfway through a line.
func TestExecProcessCtrlC(t *testing.T) {
	api := newFakeAPI(t, hang)
	cmd := kcodex(t, api, "exec", "会吗？")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.arrived: // the request is out, the model "thinking"
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("no request came in; stderr:\n%s", stderr.String())
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if code := exitCode(t, err); code != 1 {
			t.Errorf("exit status %d, want 1", code)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("kcodex did not stop after Ctrl+C")
	}
	// The request it stopped was sent: Lesson 89.
	if !regexp.MustCompile(`turn interrupted\ncost: not known\n  not in it: 1 request with no usage \(1 stopped\), about [\d,]+ tokens in, 0 out\n$`).MatchString(stderr.String()) {
		t.Errorf("stderr does not end with turn interrupted, and what it cost:\n%s", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", stdout.String())
	}
}
