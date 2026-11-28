package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

func message(id, text string) codexapi.Item {
	return codexapi.Item{Type: "message", ID: id, Role: "assistant", Phase: "final_answer",
		Content: []codexapi.ContentPart{{Type: "output_text", Text: text}}}
}

func TestCollect(t *testing.T) {
	usage := &codexapi.Usage{InputTokens: 10, OutputTokens: 2}
	s := Replay(
		codexapi.Created{ResponseID: "resp_1"},
		codexapi.OutputItemDone{Item: codexapi.Item{Type: "reasoning", ID: "rs_1"}},
		codexapi.OutputItemDone{Item: message("msg_1", "好")},
		codexapi.Completed{ResponseID: "resp_1", Usage: usage},
	)
	r, err := Collect(s)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "resp_1" || r.Status != "completed" || r.Usage != usage {
		t.Errorf("reply = %+v", r)
	}
	if len(r.Output) != 2 || r.Output[0].ID != "rs_1" || r.Output[1].ID != "msg_1" {
		t.Errorf("output = %+v, want rs_1 then msg_1", r.Output)
	}
	if r.FinalAnswer() != "好" {
		t.Errorf("FinalAnswer() = %q", r.FinalAnswer())
	}
}

// A reply that stops before Completed is not a reply: the items so far may
// be only part of it.
func TestCollectCutShort(t *testing.T) {
	s := Replay(
		codexapi.Created{ResponseID: "resp_1"},
		codexapi.OutputItemDone{Item: message("msg_1", "一半")},
	)
	r, err := Collect(s)
	if !errors.Is(err, ErrStreamClosed) || r != nil {
		t.Errorf("Collect = %v, %v; want nil, ErrStreamClosed", r, err)
	}
	if err.Error() != "stream closed before response.completed" {
		t.Errorf("error = %q", err)
	}
}

// broken is a stream whose connection drops after one event.
type broken struct {
	sent, closed bool
}

func (b *broken) Recv() (codexapi.Event, error) {
	if !b.sent {
		b.sent = true
		return codexapi.Created{ResponseID: "resp_1"}, nil
	}
	return nil, io.ErrUnexpectedEOF
}

func (b *broken) Close() error { b.closed = true; return nil }

func TestCollectError(t *testing.T) {
	b := &broken{}
	if _, err := Collect(b); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
	}
	if !b.closed {
		t.Error("Collect did not close the stream")
	}
}

// TestResponses sends a prompt to a fake Responses API, which answers with
// a recorded reply, and reads it back as events.
func TestResponses(t *testing.T) {
	reply, err := os.ReadFile("../codexapi/testdata/response_function_call.json")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply)
	}))
	defer srv.Close()

	m := Responses{Client: &codexapi.Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}}
	s, err := m.Stream(context.Background(), Prompt{
		Model:     "gpt-6-luna",
		Input:     []codexapi.Item{codexapi.UserMessage("看看 go.mod")},
		Reasoning: &codexapi.Reasoning{Effort: "high"},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Collect(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.FunctionCalls()) != 3 || r.Usage == nil || r.Usage.InputTokens != 119 {
		t.Errorf("reply: %d calls, usage %+v; want 3 calls, input 119", len(r.FunctionCalls()), r.Usage)
	}
	// The Prompt says what to send; how is up to Responses.
	if body["model"] != "gpt-6-luna" || body["store"] != false || body["stream"] != false {
		t.Errorf("request body = %v", body)
	}
}

// An error reply is no reply: Stream fails, with the API's error.
func TestResponsesError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached.","type":"requests","code":"rate_limit_exceeded"}}`))
	}))
	defer srv.Close()
	m := Responses{Client: &codexapi.Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}}
	_, err := m.Stream(context.Background(), Prompt{Model: "gpt-6-luna"})
	var apiErr *codexapi.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Errorf("err = %v, want a 429 APIError", err)
	}
}
