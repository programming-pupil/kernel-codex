package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
)

// useModel points the debug commands at m instead of the real API for
// the rest of the test; and exec, whatever its provider (Lesson 26).
func useModel(t *testing.T, m model.Model) {
	t.Helper()
	saved, savedDial := connect, dial
	connect = func(io.Writer) (model.Model, error) { return m, nil }
	dial = func(provider.Info, provider.LookupEnv) (model.Model, error) { return m, nil }
	t.Cleanup(func() { connect, dial = saved, savedDial })
}

// callReply is the first reply of debug call's tests, recorded from the
// real API: the model thought, then asked for go.mod, Makefile and the CI
// file at once.
const callReply = "../../codexapi/testdata/response_function_call.json"

// workDir makes a working directory with go.mod and the CI file; Makefile,
// the third file the model asks for, is missing on purpose.
func workDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.mod":                   "module example\n\ngo 1.25\n",
		".github/workflows/ci.yml": "go-version: 1.25.x\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
}

// TestDebugCall checks the second request: the first request's input, then
// the reply's items as they came, then one result per call, same call_id.
func TestDebugCall(t *testing.T) {
	m := modeltest.New(t, modeltest.Recorded(t, callReply), modeltest.Answer("不会。"))
	useModel(t, m)
	workDir(t)

	var stdout, stderr bytes.Buffer
	code := run([]string{"debug", "call", "降到 1.21，CI 会不会出问题？"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	prompts := m.Prompts()
	if len(prompts) != 2 {
		t.Fatalf("got %d requests, want 2", len(prompts))
	}
	p := prompts[1]
	if len(p.Tools) != 1 || p.Tools[0].Name != "read_file" {
		t.Errorf("tools = %+v, want read_file", p.Tools)
	}
	want := []string{"message", "message", "reasoning", "function_call", "function_call", "function_call",
		"function_call_output", "function_call_output", "function_call_output"}
	var got []string
	for _, it := range p.Input {
		got = append(got, it.Type)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("input types\n got: %v\nwant: %v", got, want)
	}
	// The reasoning item goes back whole.
	if r := p.Input[2]; r.ID == "" || r.EncryptedContent == "" {
		t.Errorf("reasoning item lost a field: %+v", r)
	}
	// Result i answers call i, and says what happened, errors included.
	results := []string{"module example\n\ngo 1.25\n", "go-version: 1.25.x\n", "error: "}
	for i := range 3 {
		call, out := p.Input[3+i], p.Input[6+i]
		if out.CallID != call.CallID {
			t.Errorf("output %d has call_id %s, want %s", i, out.CallID, call.CallID)
		}
		if !strings.HasPrefix(out.Output, results[i]) {
			t.Errorf("output %d = %q, want it to start with %q", i, out.Output, results[i])
		}
	}
	if !strings.Contains(stdout.String(), "answer: 不会。") {
		t.Errorf("stdout is missing the answer:\n%s", stdout.String())
	}
}

// TestDebugCallOverHTTP runs the same call through the real model
// (model.Responses) against a fake API server, to check what goes over
// the wire: the JSON body of request 2, and the reply read back from JSON.
func TestDebugCallOverHTTP(t *testing.T) {
	first, err := os.ReadFile(callReply)
	if err != nil {
		t.Fatal(err)
	}
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		if len(bodies) == 1 {
			_, _ = w.Write(first)
			return
		}
		_, _ = w.Write([]byte(`{"id":"resp_2","status":"completed","output":[{"type":"message",` +
			`"id":"msg_2","role":"assistant","phase":"final_answer","status":"completed",` +
			`"content":[{"type":"output_text","text":"不会。"}]}]}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "call", "降到 1.21 会怎样？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if len(bodies) != 2 {
		t.Fatalf("got %d requests, want 2", len(bodies))
	}
	var req struct {
		Store bool             `json:"store"`
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(bodies[1], &req); err != nil {
		t.Fatal(err)
	}
	// Each kind of item keeps its required fields on the wire: summary [] too.
	r := req.Input[2]
	if r["type"] != "reasoning" || r["summary"] == nil || r["encrypted_content"] == nil {
		t.Errorf("reasoning item on the wire: %v", r)
	}
	var items struct {
		Input []codexapi.Item `json:"input"`
	}
	_ = json.Unmarshal(bodies[1], &items)
	if req.Store || len(items.Input) != 9 || modeltest.PairingError(items.Input) != nil {
		t.Errorf("request 2: store %v, %d items, pairing: %v", req.Store, len(items.Input),
			modeltest.PairingError(items.Input))
	}
	if !strings.Contains(stdout.String(), "answer: 不会。") {
		t.Errorf("stdout is missing the answer:\n%s", stdout.String())
	}
}

func TestRunTool(t *testing.T) {
	workDir(t)
	root, err := os.OpenRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	tests := []struct {
		name, tool, args, want string
	}{
		{"reads a file", "read_file", `{"path":"go.mod"}`, "module example"},
		{"missing file", "read_file", `{"path":"Makefile"}`, "error: "},
		{"leaves the directory", "read_file", `{"path":"../secret"}`, "error: "},
		{"arguments not JSON", "read_file", `{"path":`, "error: arguments are not valid JSON"},
		{"unknown tool", "rm", `{}`, "error: unknown tool rm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runTool(root, codexapi.Item{Type: "function_call", Name: tt.tool, Arguments: tt.args})
			if !strings.HasPrefix(got, tt.want) {
				t.Errorf("runTool = %q, want it to start with %q", got, tt.want)
			}
		})
	}
}

// TestDebugCallExperiments breaks request 2 on purpose. The fake refuses
// it the way the real API does; a refused request uses no reply.
func TestDebugCallExperiments(t *testing.T) {
	tests := []struct {
		x        string
		wantCode int
		want     string // in stdout, or in stderr when the call fails
	}{
		{"drop-output", 1, "HTTP 400 invalid_request_error: No tool output found for function call call_13b2a86de366458081bb88b56061c13c."},
		{"orphan-output", 1, "HTTP 400 invalid_request_error: No tool call found for function call output with call_id call_nobody_made_this."},
		{"drop-reasoning", 0, "input tokens: 900 with reasoning, 800 without"},
	}
	for _, tt := range tests {
		t.Run(tt.x, func(t *testing.T) {
			// Reply 1 is the recorded one; after that, an answer whose
			// usage counts 100 input tokens per input item.
			first := modeltest.Recorded(t, callReply)
			m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
				if n == 1 {
					return first
				}
				r := modeltest.Answer("不会。")
				r.Events[len(r.Events)-1] = codexapi.Completed{Usage: &codexapi.Usage{InputTokens: 100 * len(p.Input)}}
				return r
			})
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run([]string{"debug", "call", "-x", tt.x, "降到 1.21 会怎样？"}, &stdout, &stderr)
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d; stderr: %s", code, tt.wantCode, stderr.String())
			}
			if out := stdout.String() + stderr.String(); !strings.Contains(out, tt.want) {
				t.Errorf("output is missing %q:\n%s", tt.want, out)
			}
			if tt.x == "drop-reasoning" {
				prompts := m.Prompts()
				if len(prompts) != 3 || slices.ContainsFunc(prompts[2].Input, func(it codexapi.Item) bool {
					return it.Type == "reasoning"
				}) {
					t.Errorf("want a third request without the reasoning item")
				}
			}
		})
	}
}

func TestDebugCallUnknownExperiment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "k")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "call", "-x", "nope", "hi"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}

// TestDebugCallSteerBetween: -x steer-between puts a user message between
// the calls and their results in request 2, where it would land if it
// went into the history the moment it came, while the tools ran. The fake
// lets it through: it checks only that calls and results pair up.
func TestDebugCallSteerBetween(t *testing.T) {
	m := modeltest.New(t, modeltest.Recorded(t, callReply), modeltest.Answer("不会。"))
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "call", "-x", "steer-between", "降到 1.21，CI 会不会出问题？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	var got []string
	for _, it := range m.Prompts()[1].Input {
		got = append(got, it.Type+" "+it.Role)
	}
	want := []string{"message developer", "message user", "reasoning ", "function_call ", "function_call ", "function_call ",
		"message user", "function_call_output ", "function_call_output ", "function_call_output "}
	if !slices.Equal(got, want) {
		t.Errorf("request 2:\n got %q\nwant %q", got, want)
	}
	if in := m.Prompts()[1].Input; in[6].Content[0].Text != steerBetween {
		t.Errorf("item 6 = %q, want %q", in[6].Content[0].Text, steerBetween)
	}
	if s := "experiment: put a user message between call_13b2a86d… and its result\n"; !strings.Contains(stdout.String(), s) {
		t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
	}
}
