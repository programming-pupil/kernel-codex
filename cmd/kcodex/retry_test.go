package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestDebugRetry spoils requests on their way to a local server playing
// the Responses API, and checks what the turn does about each fault: how
// many requests go out, how many reach the server, and what the one that
// reaches it after a fault carries.
func TestDebugRetry(t *testing.T) {
	call := func(send func(...string), hold func()) {
		send(sseCreated, sseAdded, sseDelta, sseCall, sseDone1)
	}
	answer := func(send func(...string), hold func()) {
		send(`{"type":"response.created","response":{"id":"resp_2"}}`, sseAnswer, sseDone2)
	}
	tests := []struct {
		name    string
		args    []string
		replies []script // of the requests that reach the server
		code    int
		out     []string // in stdout, in this order
		also    string   // in stdout, anywhere: printed as the turn goes on
		last    []string // types of the last request's input
	}{{
		name: "stream cut after the call: the call is kept, run once, its result sent",
		args: []string{"-fault", "cut:call"}, replies: []script{call, answer},
		out: []string{"start read_file", "request 1 failed: stream closed before response.completed",
			"retry 1/5 in ", "request 2 sent", "answer: 不会。", "requests: 2 sent, 2 reached the server"},
		also: "fault request 1: stream cut after the first call", // as the tool starts, or just after
		last: []string{"developer", "message", "function_call", "function_call_output"},
	}, {
		name: "stream cut after the call, after-complete: the reply is dropped, the same request again",
		args: []string{"-mode", "after-complete", "-fault", "cut:1"}, replies: []script{call, call, answer},
		out: []string{"fault request 1: stream cut after item 1",
			"request 1 failed: stream closed before response.completed", "retry 1/5 in ",
			"request 2 sent", "reply 2 whole", "request 3 sent", "answer: 不会。", "requests: 3 sent, 3 reached the server"},
		last: []string{"developer", "message", "function_call", "function_call_output"},
	}, {
		name: "stream stalls: the idle timeout, then again",
		args: []string{"-fault", "stall:0"}, replies: []script{call, call, answer},
		out: []string{"fault request 1: stream stalls after item 0",
			"request 1 failed: idle timeout waiting for SSE", "retry 1/5 in ", "request 2 sent",
			"answer: 不会。", "requests: 3 sent, 3 reached the server"},
	}, {
		name: "hung up, then a 500: twice again",
		args: []string{"-fault", "eof,500"}, replies: []script{answer},
		out: []string{"fault request 1: connection closed before the reply", "request 1 failed: ", ": EOF",
			"retry 1/5 in ", "fault request 2: 500 server error", "request 2 failed: HTTP 500 server_error",
			"retry 2/5 in ", "request 3 sent", "answer: 不会。", "requests: 3 sent, 1 reached the server"},
	}, {
		name: "rate limited with no word on when: not again",
		args: []string{"-fault", "429"}, code: 1,
		out: []string{"fault request 1: 429 rate limited, no Retry-After",
			"error: HTTP 429 rate_limit_exceeded: Rate limit reached for requests.", "requests: 1 sent, 0 reached the server"},
	}, {
		name: "rate limited for a minute: steered input cuts the wait short",
		args: []string{"-fault", "429:60s", "-after", "200ms"}, replies: []script{answer},
		out: []string{"fault request 1: 429 rate limited, Retry-After: 60",
			"request 1 failed: HTTP 429 rate_limit_exceeded", "retry 1/5 in ",
			"wait cut short: input came in", `input user "简单说"`,
			"request 2 sent", "answer: 不会。", "requests: 2 sent, 1 reached the server"},
		also: `steer "简单说": steered into turn`,
		last: []string{"developer", "message", "message"},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodies := useStreamServer(t, tt.replies...)
			workDir(t)
			args := append([]string{"debug", "retry"}, tt.args...)
			args = append(args, "降到 1.21 会怎样？")
			if strings.Contains(tt.name, "steered") {
				args = append(args, "简单说")
			}
			var stdout, stderr bytes.Buffer
			start := time.Now()
			code := run(args, &stdout, &stderr)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.code, stderr.String())
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("took %v", took)
			}
			out := stdout.String()
			at := 0
			for _, s := range tt.out {
				i := strings.Index(out[at:], s)
				if i < 0 {
					t.Errorf("stdout is missing %q after byte %d:\n%s", s, at, out)
					break
				}
				at += i + len(s)
			}
			if !strings.Contains(out, tt.also) {
				t.Errorf("stdout is missing %q:\n%s", tt.also, out)
			}
			if len(*bodies) != len(tt.replies) {
				t.Errorf("%d requests reached the server, want %d", len(*bodies), len(tt.replies))
			}
			if tt.last == nil || len(*bodies) == 0 {
				return
			}
			var req codexapi.ResponsesRequest
			if err := json.Unmarshal((*bodies)[len(*bodies)-1], &req); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, it := range req.Input {
				kind := it.Type
				if it.Type == "message" && it.Role == "developer" {
					kind = "developer"
				}
				got = append(got, kind)
			}
			if strings.Join(got, " ") != strings.Join(tt.last, " ") {
				t.Errorf("last request: input %q, want %q", got, tt.last)
			}
		})
	}
}

func TestParseFaults(t *testing.T) {
	got, err := parseFaults("ok, cut:2,stall:0,eof,429,429:1.5s,500,offline,stall:call")
	if err != nil {
		t.Fatal(err)
	}
	want := []fault{{kind: "ok"}, {kind: "cut", items: 2}, {kind: "stall"}, {kind: "eof"},
		{kind: "429"}, {kind: "429", wait: 1500 * time.Millisecond}, {kind: "500"}, {kind: "offline"}, {kind: "stall", call: true}}
	if len(got) != len(want) {
		t.Fatalf("parseFaults = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("fault %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if s := want[5].String(); s != "429 rate limited, Retry-After: 2" {
		t.Errorf("String() = %q", s)
	}
	for _, bad := range []string{"cut", "cut:x", "stall:-1", "429:soon", "500:1", "flood"} {
		if _, err := parseFaults(bad); err == nil {
			t.Errorf("parseFaults(%q): no error", bad)
		}
	}
}
