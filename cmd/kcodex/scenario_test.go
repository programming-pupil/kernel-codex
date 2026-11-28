package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestDebugCallScenarios scripts replies a real model will not give on cue
// and checks what debug call does with each. No network, no key: every case
// runs in a few milliseconds and the same way each time.
func TestDebugCallScenarios(t *testing.T) {
	call := func(name, args string) modeltest.Reply {
		return modeltest.Calls(modeltest.Call("call_1", name, args))
	}
	tests := []struct {
		name     string
		script   []modeltest.Reply
		wantCode int
		want     []string // in stdout or stderr
	}{{
		name:   "unknown tool",
		script: []modeltest.Reply{call("rm", `{"path":"go.mod"}`), modeltest.Answer("没有 rm 这个工具。")},
		want:   []string{`run rm {"path":"go.mod"} → error: unknown tool rm`, "answer: 没有 rm 这个工具。"},
	}, {
		name:   "arguments not JSON",
		script: []modeltest.Reply{call("read_file", `{"path":`), modeltest.Answer("参数写错了。")},
		want:   []string{"→ error: arguments are not valid JSON", "answer: 参数写错了。"},
	}, {
		name:   "file outside the directory",
		script: []modeltest.Reply{call("read_file", `{"path":"../secret.txt"}`), modeltest.Answer("读不到。")},
		want:   []string{`run read_file {"path":"../secret.txt"} → error: `, "answer: 读不到。"},
	}, {
		name: "stream cut short",
		script: []modeltest.Reply{{Events: []codexapi.Event{
			codexapi.Created{ResponseID: "resp_1"},
			codexapi.OutputItemDone{Item: modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)},
		}}},
		wantCode: 1,
		want:     []string{"kcodex: stream closed before response.completed"},
	}, {
		name: "rate limited",
		script: []modeltest.Reply{modeltest.Fail(&codexapi.APIError{StatusCode: 429, Type: "requests",
			Code: "rate_limit_exceeded", Message: "Rate limit reached for requests."})},
		wantCode: 1,
		want:     []string{"kcodex: HTTP 429 rate_limit_exceeded: Rate limit reached for requests."},
	}, {
		name: "more tools after the results",
		script: []modeltest.Reply{call("read_file", `{"path":"go.mod"}`),
			modeltest.Calls(modeltest.Call("call_2", "read_file", `{"path":"Makefile"}`))},
		want: []string{"(the model wants more tools: the loop that keeps going comes later)"},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, tt.script...)
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run([]string{"debug", "call", "降到 1.21 会怎样？"}, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.wantCode, stderr.String())
			}
			out := stdout.String() + stderr.String()
			for _, s := range tt.want {
				if !strings.Contains(out, s) {
					t.Errorf("output is missing %q:\n%s", s, out)
				}
			}
			// No check here that every call got its result: the fake
			// checks every request the way the API does, for every test.
		})
	}
}
