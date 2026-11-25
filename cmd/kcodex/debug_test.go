package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestDebugResponses(t *testing.T) {
	reply, err := os.ReadFile("../../codexapi/testdata/response.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "test-key")

	var stdout, stderr bytes.Buffer
	code := run([]string{"debug", "responses", "Go 里怎么把字符串转成整数？"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	for _, want := range []string{
		"→ POST /responses",
		`"role": "developer"`,
		`"text": "Go 里怎么把字符串转成整数？"`,
		"← 200 OK",
		"answer: 用标准库 `strconv.Atoi`",
		"usage: input 36 (cached 0), output 79 (reasoning 42)",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout is missing %q", want)
		}
	}
	if strings.Contains(stdout.String(), "test-key") {
		t.Error("stdout shows the API key")
	}
}

func TestDebugResponsesUsage(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		key      string
		wantCode int
		wantErr  string
	}{
		{"no subcommand", []string{"debug"}, "k", 2, "kcodex debug responses"},
		{"no prompt", []string{"debug", "responses"}, "k", 2, "kcodex debug responses"},
		{"no key", []string{"debug", "responses", "hi"}, "", 1, "OPENAI_API_KEY is not set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", tt.key)
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantErr)
			}
		})
	}
}
