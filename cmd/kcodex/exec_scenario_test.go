package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecScenarios plays the ways a turn can go, the same scripts as
// debug turn's, and checks what kcodex exec makes of each: what the person
// watching sees on stderr, what a script gets on stdout, the exit status.
// stdout holds the answer and nothing else, or nothing at all.
func TestExecScenarios(t *testing.T) {
	read := func(callID, path string) codexapi.Item {
		return modeltest.Call(callID, "read_file", `{"path":"`+path+`"}`)
	}
	notDone := func(r modeltest.Reply) modeltest.Reply {
		endTurn := false
		r.Events[len(r.Events)-1] = codexapi.Completed{ResponseID: "resp_partial", EndTurn: &endTurn}
		return r
	}
	limited := &codexapi.APIError{StatusCode: 429, Type: "requests",
		Code: "rate_limit_exceeded", Message: "Rate limit reached for requests."}
	cut := modeltest.Reply{Events: []codexapi.Event{
		codexapi.Created{ResponseID: "resp_cut"},
		codexapi.OutputItemDone{Item: read("call_cut", "go.mod")},
	}}
	tests := []struct {
		name     string
		script   []modeltest.Reply
		requests int
		code     int
		stdout   string
		stderr   []string
	}{{
		name:     "answers right away",
		script:   []modeltest.Reply{modeltest.Answer("会。")},
		requests: 1, stdout: "会。\n",
		stderr: []string{"kcodex\n会。\n"},
	}, {
		name:     "unknown tool",
		script:   []modeltest.Reply{modeltest.Calls(modeltest.Call("call_1", "rm", `{"path":"go.mod"}`)), modeltest.Answer("没有 rm 这个工具。")},
		requests: 2, stdout: "没有 rm 这个工具。\n",
		stderr: []string{"tool\nrm {\"path\":\"go.mod\"}\n failed in ", "error: unknown tool rm\n"},
	}, {
		name: "wrong file, then the right one",
		script: []modeltest.Reply{modeltest.Calls(read("call_1", "go.sum")), modeltest.Calls(read("call_2", "go.mod")),
			modeltest.Answer("go.mod 写的是 1.25。")},
		requests: 3, stdout: "go.mod 写的是 1.25。\n",
		stderr: []string{"read_file {\"path\":\"go.sum\"}\n failed in ", "read_file {\"path\":\"go.mod\"}\n succeeded in ",
			"module example\n\ngo 1.25\n"},
	}, {
		name: "an answer and a call in one reply",
		script: []modeltest.Reply{modeltest.Items(modeltest.Message("final_answer", "多半不会。"), read("call_1", "go.mod")),
			modeltest.Answer("不会。")},
		requests: 2, stdout: "不会。\n", // the last answer only
		stderr: []string{"kcodex\n多半不会。\n", "kcodex\n不会。\n"},
	}, {
		name: "end_turn false",
		script: []modeltest.Reply{notDone(modeltest.Items(modeltest.Message("partial_answer", "先说 go.mod："))),
			modeltest.Answer("它要求 1.25。")},
		requests: 2, stdout: "它要求 1.25。\n",
		stderr: []string{"kcodex\n先说 go.mod：\n", "kcodex\n它要求 1.25。\n"},
	}, {
		name:     "nothing to say",
		script:   []modeltest.Reply{modeltest.Items()},
		requests: 1, stdout: "",
	}, {
		name:     "rate limited",
		script:   []modeltest.Reply{modeltest.Calls(read("call_1", "go.mod")), modeltest.Fail(limited)},
		requests: 2, code: 1,
		stderr: []string{" succeeded in ", "ERROR: request 2: HTTP 429 rate_limit_exceeded: Rate limit reached for requests.\n"},
	}, {
		name: "stream cut short",
		// Lesson 15: exec no longer gives up on a stream cut short: it
		// sends the request again, and the answer comes.
		script:   []modeltest.Reply{modeltest.Calls(read("call_1", "go.mod")), cut, modeltest.Answer("不会。")},
		requests: 3, stdout: "不会。\n",
		stderr: []string{"reconnecting 1/5 in ", ": stream closed before response.completed\n", "kcodex\n不会。\n"},
	}, {
		name:     "interrupted",
		script:   []modeltest.Reply{modeltest.Calls(read("call_1", "go.mod")), modeltest.Fail(context.Canceled)},
		requests: 2, code: 1,
		stderr: []string{" succeeded in ", "turn interrupted\n"},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, tt.script...)
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run([]string{"exec", "降到 1.21 会怎样？"}, &stdout, &stderr)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.code, stderr.String())
			}
			if n := len(m.Prompts()); n != tt.requests {
				t.Errorf("sent %d requests, want %d", n, tt.requests)
			}
			if stdout.String() != tt.stdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.stdout)
			}
			for _, s := range tt.stderr {
				if !strings.Contains(stderr.String(), s) {
					t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
				}
			}
		})
	}
}
