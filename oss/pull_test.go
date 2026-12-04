package oss_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/oss"
	"github.com/programming-pupil/kernel-codex/oss/osstest"
)

// GiB is a layer of 1 GB, as Codex counts them.
const GiB = 1 << 30

// layers are two made-up layers, 1 GB and 3 GB, and a small one.
var layers = []osstest.Layer{
	{Digest: "sha256:1111111111111111111111111111111111111111111111111111111111111111", Size: GiB},
	{Digest: "sha256:2222222222222222222222222222222222222222222222222222222222222222", Size: 3 * GiB},
	{Digest: "sha256:3333333333333333333333333333333333333333333333333333333333333333", Size: 18},
}

// report keeps what Ready reports.
type report struct {
	events   []oss.PullEvent
	warnings []string
	output   strings.Builder
}

func (r *report) Pull(_ string, e oss.PullEvent) { r.events = append(r.events, e) }
func (r *report) Warn(msg string)                { r.warnings = append(r.warnings, msg) }
func (r *report) Output() io.Writer              { return &r.output }

// TestOllamaReady: there, new enough, has the model: three questions, no
// pull. Codex asks the same (version_check_reuses_existing_ollama_client:
// /api/tags twice, /api/version once, with a base_url not ending in /v1).
func TestOllamaReady(t *testing.T) {
	ctx := context.Background()
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{oss.DefaultOllamaModel}})
	if err := oss.NewOllama(fake.Root(), nil).Ready(ctx, oss.DefaultOllamaModel, &report{}); err != nil {
		t.Fatal(err)
	}
	if got, want := fake.Requests(), []string{"GET /api/tags", "GET /api/version", "GET /api/tags"}; !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	old := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.12.0"})
	if err := oss.NewOllama(old.URL(), nil).Ready(ctx, oss.DefaultOllamaModel, &report{}); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Errorf("Ready on 0.12.0: %v", err)
	}
	if got := old.Requests(); slices.Contains(got, "GET /api/tags") || slices.Contains(got, "POST /api/pull") {
		t.Errorf("went on after too old: %q", got)
	}
	if err := oss.NewOllama(osstest.Closed(t), nil).Ready(ctx, oss.DefaultOllamaModel, &report{}); !errors.Is(err, oss.ErrOllamaNotRunning) {
		t.Errorf("Ready with no server: %v", err)
	}
}

// TestOllamaReadyPulls: a model the server has not got is pulled, any
// model, not only the default; each line goes to the report as it comes,
// and the server has it after.
func TestOllamaReadyPulls(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{"qwen3:8b"}})
	var r report
	if err := oss.NewOllama(fake.URL(), nil).Ready(context.Background(), "gemma3:4b", &r); err != nil {
		t.Fatal(err)
	}
	if got := fake.Requests(); got[len(got)-1] != "POST /api/pull" {
		t.Errorf("asked %q", got)
	}
	if !slices.Contains(fake.Models(), "gemma3:4b") {
		t.Errorf("models after: %q", fake.Models())
	}
	if len(r.events) != len(osstest.PullLines(osstest.GPTOSS20B...)) || r.events[len(r.events)-1].Status != "success" {
		t.Errorf("events: %+v", r.events)
	}
}

// TestPullErrorInStream: a misspelled model gets 200, "pulling manifest",
// then the error, in the stream. The lines say it failed, not the status.
func TestPullErrorInStream(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
		Pull: func(string) osstest.PullScript { return osstest.PullScript{Lines: osstest.PullNotFound()} }})
	var r report
	err := oss.NewOllama(fake.URL(), nil).Ready(context.Background(), "gpt-oss:21b", &r)
	if got, want := errText(err), "pull failed: pull model manifest: file does not exist"; got != want {
		t.Errorf("Ready: %q, want %q", got, want)
	}
	if slices.Contains(fake.Models(), "gpt-oss:21b") {
		t.Error("the model is there after a failed pull")
	}
}

// TestPullRefused: a pull refused before it starts says the status, and
// what Ollama said.
func TestPullRefused(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
		Pull: func(string) osstest.PullScript {
			return osstest.PullScript{Status: http.StatusBadRequest, Error: "invalid model name"}
		}})
	err := oss.NewOllama(fake.URL(), nil).Pull(context.Background(), "a b", func(oss.PullEvent) {})
	if got, want := errText(err), "failed to start pull: HTTP 400 Bad Request: invalid model name"; got != want {
		t.Errorf("Pull: %q, want %q", got, want)
	}
}

// TestPullNoSuccess: a stream that ends with no "success" failed, whether
// it ends cleanly or the connection is cut.
func TestPullNoSuccess(t *testing.T) {
	half := osstest.PullLines(osstest.GPTOSS20B...)[:4]
	for _, cut := range []bool{false, true} {
		fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
			Pull: func(string) osstest.PullScript { return osstest.PullScript{Lines: half, Cut: cut} }})
		n := 0
		err := oss.NewOllama(fake.URL(), nil).Pull(context.Background(), oss.DefaultOllamaModel, func(oss.PullEvent) { n++ })
		if err == nil || !strings.HasPrefix(err.Error(), "pull stream ended unexpectedly without success") || n != len(half) {
			t.Errorf("cut %v: %v after %d events", cut, err, n)
		}
	}
}

// TestPullLongLine: a line of 128 KB is read whole, as in Codex's test
// (test_pull_model_stream_parses_large_json_lines); bufio.Scanner would
// stop at 64 KB. A line that is not JSON is skipped.
func TestPullLongLine(t *testing.T) {
	long := `{"status":"pulling layers","padding":"` + strings.Repeat("x", 128*1024) + `"}`
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
		Pull: func(string) osstest.PullScript {
			return osstest.PullScript{Lines: []string{long, "not json", `{"status":"success"}`}}
		}})
	var got []string
	err := oss.NewOllama(fake.URL(), nil).Pull(context.Background(), oss.DefaultOllamaModel, func(e oss.PullEvent) { got = append(got, e.Status) })
	if err != nil || !slices.Equal(got, []string{"pulling layers", "success"}) {
		t.Errorf("Pull: %v, %q", err, got)
	}
}

// TestPullStopped: a pull whose context ends stops, and says why.
func TestPullStopped(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
		Pull: func(string) osstest.PullScript {
			return osstest.PullScript{Lines: osstest.PullLines(osstest.GPTOSS20B...), Delay: time.Second}
		}})
	ctx, cancel := context.WithCancel(context.Background())
	err := oss.NewOllama(fake.URL(), nil).Pull(ctx, oss.DefaultOllamaModel, func(oss.PullEvent) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Pull: %v", err)
	}
}

// TestReadyCannotList: models that cannot be listed stop nothing: a
// warning, no pull; the requests will tell.
func TestReadyCannotList(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	defer srv.Close()
	var r report
	if err := oss.NewOllama(srv.URL+"/v1", nil).Ready(context.Background(), oss.DefaultOllamaModel, &r); err != nil {
		t.Fatal(err)
	}
	want := "could not list Ollama's models (GET /api/tags: 500 Internal Server Error): not pulling gpt-oss:20b"
	if !slices.Equal(r.warnings, []string{want}) || slices.Contains(fake.Requests(), "POST /api/pull") {
		t.Errorf("warnings %q, requests %q", r.warnings, fake.Requests())
	}
}

// pull runs the lines of a pull of layers through a Progress.
func pull(t *testing.T, terminal bool, ls ...osstest.Layer) string {
	t.Helper()
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18",
		Pull: func(string) osstest.PullScript { return osstest.PullScript{Lines: osstest.PullLines(ls...)} }})
	var b strings.Builder
	p := &oss.Progress{W: &b, Terminal: terminal}
	if err := oss.NewOllama(fake.URL(), nil).Ready(context.Background(), "m", p); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestProgressSums: the bytes here out of all, summed over the layers: a
// layer done does not send the count back to 0. Off a terminal, a line a
// tenth of the way.
func TestProgressSums(t *testing.T) {
	got := pull(t, false, layers...)
	want := "kcodex: pulling m into Ollama\n" +
		"0.25/1.00 GB (25.0%)\n0.50/1.00 GB (50.0%)\n0.75/1.00 GB (75.0%)\n1.00/1.00 GB (100.0%)\n" +
		"1.75/4.00 GB (43.8%)\n2.50/4.00 GB (62.5%)\n3.25/4.00 GB (81.2%)\n4.00/4.00 GB (100.0%)\n" +
		"verifying sha256 digest\nwriting manifest\npulled m\n"
	if got != want {
		t.Errorf("progress:\n%s\nwant:\n%s", got, want)
	}
}

// TestProgressTerminal: on a terminal the line overwrites itself, and
// what is here never goes back down: the second layer starts at 1 GB,
// not at 0. A layer here already counts as here.
func TestProgressTerminal(t *testing.T) {
	resumed := slices.Clone(layers)
	resumed[1].Have = 2 * GiB
	got := pull(t, true, resumed...)
	head, rest, _ := strings.Cut(got, "\n")
	bar, tail, _ := strings.Cut(rest, "\n")
	if head != "kcodex: pulling m into Ollama" || tail != "verifying sha256 digest\nwriting manifest\npulled m\n" {
		t.Fatalf("progress:\n%q", got)
	}
	var done []string
	for _, s := range strings.Split(strings.TrimPrefix(bar, "\r"), "\r") {
		done = append(done, strings.Fields(s)[0])
	}
	want := []string{"0.00/1.00", "0.25/1.00", "0.50/1.00", "0.75/1.00", "1.00/1.00", // the first layer
		"3.00/4.00", "3.25/4.00", "4.00/4.00", // the second, 2 GB of 3 here
		"4.00/4.00", "4.00/4.00", "4.00/4.00", "4.00/4.00", "4.00/4.00"} // 18 bytes
	if !slices.Equal(done, want) {
		t.Errorf("progress %q\nwant     %q", done, want)
	}
}
