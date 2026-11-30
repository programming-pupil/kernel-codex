package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// A reply, as a server writes it: send puts events on the wire at once,
// hold keeps the connection open, saying nothing.
type script func(send func(events ...string), hold func())

// useStreamServer points debug call at a local server that answers the
// n-th request with the n-th script, over SSE, and records the requests.
// The idle timeout is short, so a stuck stream fails the test fast.
func useStreamServer(t *testing.T, replies ...script) *[][]byte {
	t.Helper()
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, body)
		n := len(bodies)
		mu.Unlock()
		if n > len(replies) {
			t.Errorf("request %d: the script has %d replies", n, len(replies))
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(events ...string) {
			for _, ev := range events {
				_, _ = io.WriteString(w, "data: "+ev+"\n\n")
			}
			w.(http.Flusher).Flush()
		}
		replies[n-1](send, func() { <-r.Context().Done() })
	}))
	t.Cleanup(srv.Close)
	saved := connect
	connect = func(trace io.Writer) (model.Model, error) {
		return model.Streaming{Client: &codexapi.Client{BaseURL: srv.URL + "/v1", APIKey: "test-key",
			Trace: trace, IdleTimeout: 300 * time.Millisecond}}, nil
	}
	t.Cleanup(func() { connect = saved })
	return &bodies
}

const (
	sseCreated = `{"type":"response.created","response":{"id":"resp_1"}}`
	sseAdded   = `{"type":"response.output_item.added","item":{"id":"fc_1","type":"function_call","arguments":"","call_id":"call_1","name":"read_file"}}`
	sseDelta   = `{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"path\":"}`
	sseCall    = `{"type":"response.output_item.done","item":{"id":"fc_1","type":"function_call","status":"completed","arguments":"{\"path\":\"go.mod\"}","call_id":"call_1","name":"read_file"}}`
	sseDone1   = `{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":100}}}`
	sseAnswer  = `{"type":"response.output_item.done","item":{"id":"msg_2","type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"不会。"}]}}`
	sseDone2   = `{"type":"response.completed","response":{"id":"resp_2","usage":{"input_tokens":120}}}`
)

// TestDebugCallStreamScenarios plays streams a real server sends only on a
// bad day, over HTTP, and checks what debug call makes of each. The
// engine is the same as with the fake model; what is tested here is how
// the stream is read: when it counts as a reply, and when as an error.
func TestDebugCallStreamScenarios(t *testing.T) {
	answer := func(send func(...string), hold func()) {
		send(`{"type":"response.created","response":{"id":"resp_2"}}`, sseAnswer, sseDone2)
	}
	tests := []struct {
		name     string
		first    script
		replies  int // requests the scenario makes
		wantCode int
		want     string // in stdout or stderr
	}{{
		name: "whole stream",
		first: func(send func(...string), hold func()) {
			send(sseCreated, sseAdded, sseDelta, sseCall, sseDone1)
		},
		replies: 2,
		want:    "answer: 不会。",
	}, {
		name: "completed, connection left open",
		first: func(send func(...string), hold func()) {
			send(sseCreated, sseCall, sseDone1)
			hold() // the reply is whole: kcodex must not wait for the end
		},
		replies: 2,
		want:    "answer: 不会。",
	}, {
		name: "cut short",
		first: func(send func(...string), hold func()) {
			send(sseCreated, sseAdded, sseDelta) // the server goes away
		},
		replies:  1,
		wantCode: 1,
		want:     "kcodex: stream closed before response.completed",
	}, {
		name: "stuck",
		first: func(send func(...string), hold func()) {
			send(sseCreated, sseAdded, sseDelta)
			hold() // connection open, nothing more
		},
		replies:  1,
		wantCode: 1,
		want:     "kcodex: idle timeout waiting for SSE",
	}, {
		name: "failed in the stream",
		first: func(send func(...string), hold func()) {
			send(sseCreated, sseAdded, `{"type":"response.failed","response":{"id":"resp_1","status":"failed",`+
				`"error":{"code":"server_error","message":"The server had an error while processing your request."}}}`)
		},
		replies:  1,
		wantCode: 1,
		want:     "kcodex: response.failed server_error: The server had an error while processing your request.",
	}, {
		name: "error event",
		first: func(send func(...string), hold func()) {
			send(sseCreated, `{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached.","param":null}`)
		},
		replies:  1,
		wantCode: 1,
		want:     "kcodex: error rate_limit_exceeded: Rate limit reached.",
	}, {
		name: "incomplete",
		first: func(send func(...string), hold func()) {
			send(sseCreated, sseCall, `{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete",`+
				`"incomplete_details":{"reason":"max_output_tokens"}}}`)
		},
		replies:  1,
		wantCode: 1,
		want:     "kcodex: response.incomplete max_output_tokens: the reply stopped before it was finished",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bodies := useStreamServer(t, tt.first, answer)
			workDir(t)
			var stdout, stderr bytes.Buffer
			start := time.Now()
			code := run([]string{"debug", "call", "降到 1.21 会怎样？"}, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.wantCode, stderr.String())
			}
			if out := stdout.String() + stderr.String(); !strings.Contains(out, tt.want) {
				t.Errorf("output is missing %q:\n%s", tt.want, out)
			}
			if len(*bodies) != tt.replies {
				t.Errorf("%d requests, want %d", len(*bodies), tt.replies)
			}
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("took %v", d)
			}
			// Request 2 carries the call and its result, paired.
			if len(*bodies) == 2 {
				var req struct {
					Input []codexapi.Item `json:"input"`
				}
				_ = json.Unmarshal((*bodies)[1], &req)
				if err := modeltest.PairingError(req.Input); err != nil {
					t.Errorf("request 2: %v", err)
				}
			}
		})
	}
}
