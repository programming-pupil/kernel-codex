package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/oss/osstest"
)

// atLocal puts the built-in ollama and lmstudio at fake servers' addresses
// for the test: never at a real server's default port.
func atLocal(t *testing.T, ollama, lmstudio string) {
	t.Helper()
	savedO, savedL := ollamaBaseURL, lmstudioBaseURL
	ollamaBaseURL, lmstudioBaseURL = ollama, lmstudio
	t.Cleanup(func() { ollamaBaseURL, lmstudioBaseURL = savedO, savedL })
}

// stdinNote is what exec says when its stdin is not a terminal, as a
// test's is not: it reads the prompt's rest from there (Lesson 8).
const stdinNote = "Reading additional input from stdin...\n"

// execOSS runs kcodex exec with args and the prompt 说好, with user as
// config.toml, on fake servers; no key is set. stderr is without
// stdinNote.
func execOSS(t *testing.T, user string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	configHome(t, user, "")
	for _, v := range []string{"OPENAI_BASE_URL", "OPENAI_API_KEY"} {
		t.Setenv(v, "")
	}
	workDir(t)
	var out, errOut bytes.Buffer
	code = run(append(append([]string{"exec"}, args...), "说好"), &out, &errOut)
	return code, out.String(), strings.TrimPrefix(errOut.String(), stdinNote)
}

// TestExecOSS: -oss -local-provider ollama checks the server, then sends
// the turn to it, with the default model, gpt-oss:20b, over the model of
// config.toml, and no key.
func TestExecOSS(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{"gpt-oss:20b"}, API: api})
	atLocal(t, fake.URL(), osstest.Closed(t))
	code, stdout, stderr := execOSS(t, "model = \"gpt-6-luna\"\n", "-oss", "-local-provider", "ollama")
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", code, stdout, stderr)
	}
	want := []string{"GET /v1/models", "GET /api/version", "GET /api/tags", "POST /v1/responses"}
	if got := fake.Requests(); !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
	if got := api.Prompts()[0].Model; got != "gpt-oss:20b" {
		t.Errorf("model %q", got)
	}
	if h := api.Requests()[0].Header.Get("Authorization"); h != "" {
		t.Errorf("Authorization %q", h)
	}
	if !strings.Contains(stderr, "\nprovider: ollama\n") || !strings.Contains(stderr, "model: gpt-oss:20b\n") {
		t.Errorf("header:\n%s", stderr)
	}
}

// TestExecOSSProvider: -local-provider comes first, then oss_provider;
// neither is an error that says both, in Codex's words, with nothing
// asked of any server.
func TestExecOSSProvider(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{"gpt-oss:20b"}, API: api})
	lms := osstest.NewLMStudio(t, osstest.LMStudioConfig{Models: []string{"openai/gpt-oss-20b"}, API: api})
	atLocal(t, fake.URL(), lms.URL())
	if code, _, stderr := execOSS(t, "oss_provider = \"ollama\"\n", "-oss"); code != 0 || !strings.Contains(stderr, "\nprovider: ollama\n") {
		t.Errorf("oss_provider = ollama: exit %d, stderr:\n%s", code, stderr)
	}
	code, _, stderr := execOSS(t, "oss_provider = \"ollama\"\n", "-oss", "-local-provider", "lmstudio")
	if code != 0 || !strings.Contains(stderr, "\nprovider: lmstudio\n") || !strings.Contains(stderr, "model: openai/gpt-oss-20b\n") {
		t.Errorf("-local-provider lmstudio: exit %d, stderr:\n%s", code, stderr)
	}
	n := len(fake.Requests()) + len(lms.Requests())
	code, _, stderr = execOSS(t, "", "-oss")
	want := "kcodex: no default OSS provider configured. Use -local-provider=provider or set oss_provider to one of: lmstudio, ollama in config.toml\n"
	if code != 1 || stderr != want {
		t.Errorf("neither: exit %d, stderr %q, want %q", code, stderr, want)
	}
	code, _, stderr = execOSS(t, "", "-oss", "-local-provider", "vllm")
	if code != 1 || stderr != "kcodex: -local-provider vllm: want one of: lmstudio, ollama\n" {
		t.Errorf("vllm: exit %d, stderr %q", code, stderr)
	}
	code, _, stderr = execOSS(t, "", "-local-provider", "ollama")
	if code != 2 || stderr != "kcodex: -local-provider goes with -oss\n" {
		t.Errorf("no -oss: exit %d, stderr %q", code, stderr)
	}
	if got := len(fake.Requests()) + len(lms.Requests()); got != n {
		t.Errorf("%d more requests to the servers", got-n)
	}
}

// TestExecOSSModel: -m names the model, and so does -c model=…; the
// server has not got it, so it is pulled first, and the turn asks for it.
func TestExecOSSModel(t *testing.T) {
	for _, args := range [][]string{{"-m", "qwen3:8b"}, {"-c", "model=qwen3:8b"}} {
		api := apitest.New(t, modeltest.Answer("好。"))
		fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{"gpt-oss:20b"}, API: api})
		atLocal(t, fake.URL(), "")
		code, _, stderr := execOSS(t, "", append([]string{"-oss", "-local-provider", "ollama"}, args...)...)
		if code != 0 {
			t.Fatalf("%q: exit %d, stderr:\n%s", args, code, stderr)
		}
		if got := api.Prompts()[0].Model; got != "qwen3:8b" || !slices.Contains(fake.Models(), "qwen3:8b") {
			t.Errorf("%q: model %q, models %q", args, got, fake.Models())
		}
	}
}

// TestExecOSSPull: a model the server has not got is pulled before the
// turn, its progress on stderr, a line a tenth of the way off a
// terminal; stdout has the answer alone.
func TestExecOSSPull(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", API: api})
	atLocal(t, fake.URL(), "")
	code, stdout, stderr := execOSS(t, "", "-oss", "-local-provider", "ollama")
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", code, stdout, stderr)
	}
	pulled := "kcodex: pulling gpt-oss:20b into Ollama\n" +
		"3.21/12.83 GB (25.0%)\n6.42/12.83 GB (50.0%)\n9.63/12.83 GB (75.0%)\n12.83/12.83 GB (100.0%)\n" +
		"verifying sha256 digest\nwriting manifest\npulled gpt-oss:20b\n"
	if !strings.HasPrefix(stderr, pulled) {
		t.Errorf("stderr:\n%s\nwant it to start:\n%s", stderr, pulled)
	}
}

// TestExecOSSPullCut: on a terminal, a pull that ends with no "success"
// leaves its progress line ended before exec says why, not with the
// error stuck on its end.
func TestExecOSSPullCut(t *testing.T) {
	useTerminal(t, true)
	half := func(string) osstest.PullScript {
		return osstest.PullScript{Lines: osstest.PullLines(osstest.GPTOSS20B...)[:4]}
	}
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Pull: half})
	atLocal(t, fake.URL(), "")
	code, _, stderr := execOSS(t, "", "-oss", "-local-provider", "ollama")
	if want := " GB (50.0%)\nkcodex: -oss: pull stream ended unexpectedly without success\n"; code != 1 || !strings.HasSuffix(stderr, want) {
		t.Errorf("exit %d, stderr %q, want it to end %q", code, stderr, want)
	}
}

// TestExecOSSNotReady: a server not running, too old, or a pull that
// fails ends exec before the turn, at once, with what to do: no retries,
// no waiting for the network.
func TestExecOSSNotReady(t *testing.T) {
	notFound := func(string) osstest.PullScript { return osstest.PullScript{Lines: osstest.PullNotFound()} }
	for _, c := range []struct {
		name   string
		ollama func() string
		want   string
	}{
		{"not running", func() string { return osstest.Closed(t) },
			"kcodex: -oss: no running Ollama server detected. Start it with: `ollama serve` (after installing). Install instructions: https://github.com/ollama/ollama?tab=readme-ov-file#ollama\n"},
		{"too old", func() string { return osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.12.11"}).URL() },
			"kcodex: -oss: Ollama 0.12.11 is too old. kcodex requires Ollama 0.13.4 or newer\n"},
		{"no such model", func() string {
			return osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Pull: notFound}).URL()
		},
			"kcodex: pulling gpt-oss:21b into Ollama\nkcodex: -oss: pull failed: pull model manifest: file does not exist\n"},
	} {
		atLocal(t, c.ollama(), "")
		code, _, stderr := execOSS(t, "", "-oss", "-local-provider", "ollama", "-m", "gpt-oss:21b")
		if code != 1 || stderr != c.want {
			t.Errorf("%s: exit %d, stderr:\n%s\nwant:\n%s", c.name, code, stderr, c.want)
		}
	}
}

// TestExecOSSRequired: the admin's model_provider wins over -oss's, as it
// wins over the user's; and -oss stops there, before any request.
func TestExecOSSRequired(t *testing.T) {
	fake := osstest.NewOllama(t, osstest.OllamaConfig{Version: "0.40.18", Models: []string{"gpt-oss:20b"}})
	atLocal(t, fake.URL(), "")
	configHome(t, "", "")
	requirements(t, "model_provider = \"openai\"\n")
	workDir(t)
	var out, errOut bytes.Buffer
	code := run([]string{"exec", "-oss", "-local-provider", "ollama", "说好"}, &out, &errOut)
	stderr := strings.TrimPrefix(errOut.String(), stdinNote)
	if code != 1 || !strings.HasSuffix(stderr, "kcodex: -oss: the requirements set model_provider = \"openai\": the turn would not run on ollama on this machine\n") ||
		!strings.Contains(stderr, `kcodex: warning: model_provider = "ollama" (flags) is overridden by`) {
		t.Errorf("exit %d, stderr:\n%s", code, stderr)
	}
	if got := fake.Requests(); got != nil {
		t.Errorf("asked Ollama %q", got)
	}
}

// TestExecOSSLMStudio: LM Studio has not got the model: lms downloads it,
// what lms prints goes to stderr, not to stdout, which has the answer
// alone; the model is loaded alongside the turn, with a request for 1
// token, and exec waits for that before it ends.
func TestExecOSSLMStudio(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	lms := osstest.NewLMStudio(t, osstest.LMStudioConfig{API: api})
	atLocal(t, osstest.Closed(t), lms.URL())
	dir, runs := osstest.LMS(t, 0, "Downloading openai/gpt-oss-20b ... 100%\n", "")
	t.Setenv("PATH", dir)
	t.Setenv("HOME", t.TempDir())
	code, stdout, stderr := execOSS(t, "", "-oss", "-local-provider", "lmstudio")
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", code, stdout, stderr)
	}
	if !strings.HasPrefix(stderr, "kcodex: downloading openai/gpt-oss-20b into LM Studio: lms get --yes openai/gpt-oss-20b\n"+
		"Downloading openai/gpt-oss-20b ... 100%\n") {
		t.Errorf("stderr:\n%s", stderr)
	}
	if got := runs(); !slices.Equal(got, []string{"get --yes openai/gpt-oss-20b"}) {
		t.Errorf("lms runs %q", got)
	}
	if got := lms.Loads(); !slices.Equal(got, []string{"openai/gpt-oss-20b"}) {
		t.Errorf("loads %q", got)
	}
	if got := api.Prompts()[0].Model; got != "openai/gpt-oss-20b" {
		t.Errorf("model %q", got)
	}
}
