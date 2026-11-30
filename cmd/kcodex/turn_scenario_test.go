package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestDebugTurnScenarios scripts the ways a turn can go and checks what
// debug turn does with each: how many requests, what it prints, how it
// ends. The last case is the script debug call gives up on.
func TestDebugTurnScenarios(t *testing.T) {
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
		wantCode int
		want     []string // in stdout or stderr
	}{{
		name:     "answers right away",
		script:   []modeltest.Reply{modeltest.Answer("会。")},
		requests: 1,
		want:     []string{"← reply 1: [2] → no tool call: the turn is over", "answer: 会。"},
	}, {
		name:     "unknown tool",
		script:   []modeltest.Reply{modeltest.Calls(modeltest.Call("call_1", "rm", `{"path":"go.mod"}`)), modeltest.Answer("没有 rm 这个工具。")},
		requests: 2,
		want:     []string{`[3] run rm {"path":"go.mod"} → error: unknown tool rm`, "answer: 没有 rm 这个工具。"},
	}, {
		name: "wrong file, then the right one",
		script: []modeltest.Reply{modeltest.Calls(read("call_1", "go.sum")), modeltest.Calls(read("call_2", "go.mod")),
			modeltest.Answer("go.mod 写的是 1.25。")},
		requests: 3,
		want:     []string{`[3] run read_file {"path":"go.sum"} → error: `, `[5] run read_file {"path":"go.mod"} → 24 bytes`},
	}, {
		name: "an answer and a call in one reply",
		script: []modeltest.Reply{modeltest.Items(modeltest.Message("final_answer", "多半不会。"), read("call_1", "go.mod")),
			modeltest.Answer("不会。")},
		requests: 2,
		want:     []string{"← reply 1: [2]–[3] → 1 tool call: run it, then send request 2", "answer: 不会。"},
	}, {
		name: "end_turn false",
		script: []modeltest.Reply{notDone(modeltest.Items(modeltest.Message("partial_answer", "先说 go.mod："))),
			modeltest.Answer("它要求 1.25。")},
		requests: 2,
		want:     []string{"← reply 1: [2] → no tool call, but end_turn false: send request 2", "answer: 它要求 1.25。"},
	}, {
		name:     "rate limited",
		script:   []modeltest.Reply{modeltest.Calls(read("call_1", "go.mod")), modeltest.Fail(limited)},
		requests: 2,
		wantCode: 1,
		want:     []string{"kcodex: request 2: HTTP 429 rate_limit_exceeded: Rate limit reached for requests."},
	}, {
		name:     "stream cut short",
		script:   []modeltest.Reply{modeltest.Calls(read("call_1", "go.mod")), cut},
		requests: 2,
		wantCode: 1,
		want:     []string{"kcodex: request 2: stream closed before response.completed"},
	}, {
		name: "more tools after the results",
		script: []modeltest.Reply{modeltest.Calls(read("call_1", "go.mod")), modeltest.Calls(read("call_2", "Makefile")),
			modeltest.Answer("Makefile 没有，看 go.mod 就够了。")},
		requests: 3,
		want:     []string{`[5] run read_file {"path":"Makefile"} → error: `, "answer: Makefile 没有，看 go.mod 就够了。"},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, tt.script...)
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run([]string{"debug", "turn", "降到 1.21 会怎样？"}, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.wantCode, stderr.String())
			}
			if n := len(m.Prompts()); n != tt.requests {
				t.Errorf("sent %d requests, want %d", n, tt.requests)
			}
			out := stdout.String() + stderr.String()
			for _, s := range tt.want {
				if !strings.Contains(out, s) {
					t.Errorf("output is missing %q:\n%s", s, out)
				}
			}
			// Every request had its calls and results paired: the fake
			// refuses one that does not, as the API does.
		})
	}
}
