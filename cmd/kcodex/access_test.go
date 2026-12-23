package main

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecAccessProgramStop: the server stops the reply, inside the
// stream, for the access program, or by the workspace's hook, with no
// message. exec sends one request, not six, and says Codex's words.
// Lesson 37.
func TestExecAccessProgramStop(t *testing.T) {
	for code, words := range map[string]string{
		"access_program_not_enabled": "The requested access program is not enabled.",
		"unsupported_access_program": "The requested access program cannot be used with this model.",
		"inference_hook_denied":      "Your workspace inference hook blocked this request.",
	} {
		t.Run(code, func(t *testing.T) {
			stopped := modeltest.Reply{
				Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"}},
				End:    &codexapi.StreamError{Event: "response.failed", Code: code},
			}
			api := apitest.New(t, stopped)
			status, stdout, stderr := execTo(t, strings.Replace(plainProvider, "%s", api.URL(), 1), nil)
			if status == 0 || stdout != "" {
				t.Fatalf("exit %d, stdout %q, stderr: %s", status, stdout, stderr)
			}
			if n := len(api.Requests()); n != 1 {
				t.Errorf("%d requests, want 1:\n%s", n, stderr)
			}
			if !strings.Contains(stderr, code+": "+words) {
				t.Errorf("stderr:\n%s", stderr)
			}
		})
	}
}
