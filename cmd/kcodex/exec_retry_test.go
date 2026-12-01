package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecRetry: exec sends again a request that failed for a reason that
// may pass, and says so on stderr; one that cannot pass ends the turn at
// once.
func TestExecRetry(t *testing.T) {
	tests := []struct {
		name     string
		script   []modeltest.Reply
		requests int
		code     int
		stderr   []string
		not      string // must not be in stderr
	}{{
		name:     "a 500, then the answer",
		script:   []modeltest.Reply{modeltest.Fail(&codexapi.APIError{StatusCode: 500, Code: "server_error", Message: "The server had an error."}), modeltest.Answer("会。")},
		requests: 2,
		stderr:   []string{"reconnecting 1/5 in ", ": HTTP 500 server_error: The server had an error.\n", "kcodex\n会。\n"},
	}, {
		name:     "no quota left",
		script:   []modeltest.Reply{modeltest.Fail(&codexapi.APIError{StatusCode: 429, Type: "insufficient_quota", Code: "insufficient_quota", Message: "You exceeded your current quota."})},
		requests: 1, code: 1,
		stderr: []string{"ERROR: request 1: HTTP 429 insufficient_quota: You exceeded your current quota.\n"},
		not:    "reconnecting",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, tt.script...)
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run([]string{"exec", "会吗？"}, &stdout, &stderr)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.code, stderr.String())
			}
			if n := len(m.Prompts()); n != tt.requests {
				t.Errorf("sent %d requests, want %d", n, tt.requests)
			}
			for _, s := range tt.stderr {
				if !strings.Contains(stderr.String(), s) {
					t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
				}
			}
			if tt.not != "" && strings.Contains(stderr.String(), tt.not) {
				t.Errorf("stderr has %q:\n%s", tt.not, stderr.String())
			}
		})
	}
}
