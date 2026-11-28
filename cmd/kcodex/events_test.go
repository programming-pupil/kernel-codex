package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestDebugEvents asks a fake Responses API, which answers with a recorded
// reply, and checks the events come out in the order of the reply.
func TestDebugEvents(t *testing.T) {
	reply, err := os.ReadFile("../../codexapi/testdata/chat_reply1_commentary.json")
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
	if code := run([]string{"debug", "events", "降到 1.21 会怎样？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	var kinds []string
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n")[1:] {
		_, ev, _ := strings.Cut(line, "← ")
		kind, _, _ := strings.Cut(ev, " ")
		kinds = append(kinds, kind)
	}
	want := "created output_item.done output_item.done output_item.done output_item.done output_item.done completed"
	if got := strings.Join(kinds, " "); got != want {
		t.Errorf("events:\n got %s\nwant %s\nstdout:\n%s", got, want, stdout.String())
	}
	if !strings.Contains(stdout.String(), "usage: input 148 (cached 0)") {
		t.Errorf("completed has no usage:\n%s", stdout.String())
	}
}
