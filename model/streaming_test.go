package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// A streamed reply, put back together by Collect: the deltas are skipped,
// the done items are kept, Completed says the rest.
func TestStreaming(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []string{
			`{"type":"response.created","response":{"id":"resp_1"}}`,
			`{"type":"response.output_item.added","item":{"id":"msg_1","type":"message","role":"assistant","phase":"final_answer","content":[]}}`,
			`{"type":"response.output_text.delta","item_id":"msg_1","delta":"不"}`,
			`{"type":"response.output_text.delta","item_id":"msg_1","delta":"会"}`,
			`{"type":"response.output_item.done","item":{"id":"msg_1","type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"不会"}]}}`,
			`{"type":"response.completed","response":{"id":"resp_1","end_turn":true,"usage":{"input_tokens":20}}}`,
		} {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
		}
	}))
	defer srv.Close()

	m := Streaming{Client: &codexapi.Client{BaseURL: srv.URL + "/v1", APIKey: "test-key"}}
	s, err := m.Stream(context.Background(), Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("会不会？")}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Collect(s)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "resp_1" || len(r.Output) != 1 || r.FinalAnswer() != "不会" || r.Usage.InputTokens != 20 {
		t.Errorf("reply = %+v", r)
	}
	if r.EndTurn == nil || !*r.EndTurn {
		t.Errorf("EndTurn = %v, want true", r.EndTurn)
	}
	if body["stream"] != true || body["store"] != false || body["model"] != "gpt-6-luna" {
		t.Errorf("request body = %v", body)
	}
}

// Cut short, the stream gives io.EOF before Completed, and Collect says so.
func TestStreamingCutShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\"}}\n\n")
	}))
	defer srv.Close()
	s, err := Streaming{Client: &codexapi.Client{BaseURL: srv.URL}}.Stream(context.Background(), Prompt{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Collect(s); !errors.Is(err, ErrStreamClosed) {
		t.Errorf("err = %v, want ErrStreamClosed", err)
	}
}

// A refused request is no stream: a nil Stream, not a nil *EventStream
// wrapped in one.
func TestStreamingError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"Rate limit reached.","type":"requests","code":"rate_limit_exceeded"}}`))
	}))
	defer srv.Close()
	s, err := Streaming{Client: &codexapi.Client{BaseURL: srv.URL}}.Stream(context.Background(), Prompt{})
	var apiErr *codexapi.APIError
	if s != nil || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Errorf("got %v, %v; want nil and a 429 APIError", s, err)
	}
}
