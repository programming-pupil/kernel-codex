package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestCaptureWithKcodex points kcodex's own client at the capture server:
// the server prints what came in, and the client gets the canned answer.
func TestCaptureWithKcodex(t *testing.T) {
	var out bytes.Buffer
	dir := t.TempDir()
	srv := httptest.NewServer(captureHandler(&out, dir))
	defer srv.Close()

	c := &codexapi.Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}
	resp, err := c.Create(context.Background(), codexapi.ResponsesRequest{
		Model: "gpt-6-luna",
		Input: []codexapi.Item{codexapi.DeveloperMessage("回答一句话。"), codexapi.UserMessage("你好")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.OutputText(); got != cannedAnswer {
		t.Errorf("OutputText() = %q, want %q", got, cannedAnswer)
	}
	for _, want := range []string{
		"→ POST /v1/responses",
		`model                "gpt-6-luna"`,
		"input                ", "2 items",
		`[0] message developer`, `"回答一句话。"`,
		`[1] message user`, `"你好"`,
		`store                false`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("capture output is missing %q\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "01.json")); err != nil {
		t.Errorf("request body not saved: %v", err)
	}
}

// TestCaptureStream checks the reply to a streamed request, the kind Codex sends.
func TestCaptureStream(t *testing.T) {
	srv := httptest.NewServer(captureHandler(io.Discard, ""))
	defer srv.Close()

	body := `{"model":"m","stream":true,"input":[],"tools":[{"type":"function","name":"exec_command"},{"type":"web_search"}]}`
	resp, err := http.Post(srv.URL+"/v1/responses", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	for _, want := range []string{"event: response.created", "event: response.output_item.done", "event: response.completed", cannedAnswer} {
		if !strings.Contains(string(data), want) {
			t.Errorf("stream is missing %q", want)
		}
	}
}

func TestCaptureListsTools(t *testing.T) {
	var out bytes.Buffer
	printFields(&out, []byte(`{"tools":[{"type":"function","name":"exec_command"},{"type":"web_search"}]}`))
	for _, want := range []string{"2 tools", "[0] function   exec_command", "[1] web_search -"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output is missing %q\n%s", want, out.String())
		}
	}
}

func TestCaptureOtherPaths(t *testing.T) {
	srv := httptest.NewServer(captureHandler(io.Discard, ""))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /v1/models = %d, want 404", resp.StatusCode)
	}
}
