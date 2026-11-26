package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// finalReply is the second reply of the fake server: just an answer.
const finalReply = `{"id":"resp_2","status":"completed","output":[{"type":"message","id":"msg_2",
"role":"assistant","phase":"final_answer","status":"completed",
"content":[{"type":"output_text","text":"不会。"}]}],
"usage":{"input_tokens":768,"output_tokens":5,"total_tokens":773}}`

// fakeModel answers the first request with the recorded function-call reply
// and every later one with finalReply, after checking the pairing rule the
// way the real API does. It keeps the request bodies.
func fakeModel(t *testing.T) (*httptest.Server, *[][]byte) {
	t.Helper()
	first, err := os.ReadFile("../../codexapi/testdata/response_function_call.json")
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
		var req struct {
			Input []codexapi.Item `json:"input"`
		}
		_ = json.Unmarshal(body, &req)
		if msg := pairingError(req.Input); msg != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
				"message": msg, "type": "invalid_request_error", "param": "input", "code": nil}})
			return
		}
		_, _ = w.Write([]byte(finalReply))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "test-key")
	return srv, &bodies
}

// pairingError applies the API's rule to an input: every function_call
// needs a function_call_output with its call_id, and every output needs its
// call. The messages are the ones the OpenAI API sends back.
func pairingError(input []codexapi.Item) string {
	calls, outputs := map[string]bool{}, map[string]bool{}
	for _, it := range input {
		switch it.Type {
		case "function_call":
			calls[it.CallID] = true
		case "function_call_output":
			outputs[it.CallID] = true
		}
	}
	for _, it := range input {
		switch {
		case it.Type == "function_call" && !outputs[it.CallID]:
			return "No tool output found for function call " + it.CallID + "."
		case it.Type == "function_call_output" && !calls[it.CallID]:
			return "No tool call found for function call output with call_id " + it.CallID + "."
		}
	}
	return ""
}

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
	_, bodies := fakeModel(t)
	workDir(t)

	var stdout, stderr bytes.Buffer
	code := run([]string{"debug", "call", "降到 1.21，CI 会不会出问题？"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if len(*bodies) != 2 {
		t.Fatalf("got %d requests, want 2", len(*bodies))
	}
	var req struct {
		Tools []codexapi.Tool  `json:"tools"`
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal((*bodies)[1], &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "read_file" {
		t.Errorf("tools = %+v, want read_file", req.Tools)
	}
	want := []string{"message", "message", "reasoning", "function_call", "function_call", "function_call",
		"function_call_output", "function_call_output", "function_call_output"}
	var got []string
	for _, it := range req.Input {
		got = append(got, it["type"].(string))
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("input types\n got: %v\nwant: %v", got, want)
	}
	// The reasoning item goes back whole: id, summary ([] included), encrypted_content.
	r := req.Input[2]
	if r["id"] == nil || r["summary"] == nil || r["encrypted_content"] == nil {
		t.Errorf("reasoning item lost a field: %v", r)
	}
	// Result i answers call i, and says what happened, errors included.
	results := []string{"module example\n\ngo 1.25\n", "go-version: 1.25.x\n", "error: "}
	for i := range 3 {
		call, out := req.Input[3+i], req.Input[6+i]
		if out["call_id"] != call["call_id"] {
			t.Errorf("output %d has call_id %v, want %v", i, out["call_id"], call["call_id"])
		}
		if !strings.HasPrefix(out["output"].(string), results[i]) {
			t.Errorf("output %d = %q, want it to start with %q", i, out["output"], results[i])
		}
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

// TestDebugCallExperiments breaks request 2 on purpose.
func TestDebugCallExperiments(t *testing.T) {
	tests := []struct {
		x        string
		wantCode int
		want     string // in stdout, or in stderr when the call fails
	}{
		{"drop-output", 1, "HTTP 400 invalid_request_error: No tool output found for function call call_13b2a86de366458081bb88b56061c13c."},
		{"orphan-output", 1, "HTTP 400 invalid_request_error: No tool call found for function call output with call_id call_nobody_made_this."},
		{"drop-reasoning", 0, "input tokens: 768 with reasoning, 768 without"},
	}
	for _, tt := range tests {
		t.Run(tt.x, func(t *testing.T) {
			_, bodies := fakeModel(t)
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
				if len(*bodies) != 3 || bytes.Contains((*bodies)[2], []byte(`"type":"reasoning"`)) {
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
