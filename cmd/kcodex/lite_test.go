package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestDebugEventsLite: with -lite, debug events sends its one request the
// Responses Lite way; the fake API holds it to Lite's terms and reads the
// tool back out of the input. -raw shows what the body cannot: the
// header, on the first line. Lesson 25.
func TestDebugEventsLite(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("好。"))
	t.Setenv("OPENAI_BASE_URL", s.URL())
	t.Setenv("OPENAI_API_KEY", "test-key")
	raw := filepath.Join(t.TempDir(), "raw.txt")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "events", "-lite", "-raw", raw, "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	p := s.Prompts()[0]
	if !p.ResponsesLite || len(p.Tools) != 1 || p.Tools[0].Name != "read_file" || len(p.Input) != 2 {
		t.Errorf("prompt %+v", p)
	}
	if !strings.Contains(stdout.String(), "tool read_file, responses lite\n") {
		t.Errorf("stdout:\n%s", stdout.String())
	}
	data, err := os.ReadFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"→ POST /responses  x-openai-internal-codex-responses-lite: true\n",
		`"type": "additional_tools"`,
		`"name": "functions"`,
		`"parallel_tool_calls": false`,
		`"context": "all_turns"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("raw file is missing %q:\n%s", want, data)
		}
	}
}
