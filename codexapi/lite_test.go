package codexapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLiteRequestJSON pins a Responses Lite request as it goes over the
// wire: the tools in an additional_tools item at the head of the input,
// the namespace's description sent though "", no tools field,
// parallel_tool_calls false where Codex puts it, before reasoning, and
// nothing in the body for ResponsesLite, which is a header. The real
// server took this shape (Lesson 25).
func TestLiteRequestJSON(t *testing.T) {
	params := json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`)
	tools := []Tool{FunctionTool("read_file", "读一个文件。", params)}
	head, err := AdditionalTools(tools)
	if err != nil {
		t.Fatal(err)
	}
	no := false
	req := ResponsesRequest{
		Model:             "gpt-6-luna",
		Input:             []Item{head, UserMessage("go.mod 里写的是哪个 Go 版本？")},
		ParallelToolCalls: &no,
		Reasoning:         &Reasoning{Effort: "low", Context: "all_turns"},
		ResponsesLite:     true,
	}
	got, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"gpt-6-luna","stream":false,"input":[` +
		`{"type":"additional_tools","role":"developer","tools":[{"type":"namespace","name":"functions","description":"","tools":[` +
		`{"type":"function","name":"read_file","description":"读一个文件。","strict":true,"parameters":` + string(params) + `}]}]},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"go.mod 里写的是哪个 Go 版本？"}]}` +
		`],"parallel_tool_calls":false,"reasoning":{"effort":"low","context":"all_turns"},"store":false}`
	if string(got) != want {
		t.Errorf("request body\n got: %s\nwant: %s", got, want)
	}

	// Without it, nothing of the above: no parallel_tool_calls at all.
	req.Input, req.ParallelToolCalls, req.ResponsesLite = []Item{UserMessage("hi")}, nil, false
	got, err = json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(got, []byte("parallel_tool_calls")) || bytes.Contains(got, []byte("additional_tools")) {
		t.Errorf("plain request carries Lite's fields: %s", got)
	}

	// And back: the item's namespaces hold the tools as they went in.
	ns, err := head.Namespaces()
	if err != nil || len(ns) != 1 || ns[0].Name != FunctionsNamespace || len(ns[0].Tools) != 1 || ns[0].Tools[0].Name != "read_file" {
		t.Errorf("Namespaces() = %+v, %v", ns, err)
	}
}

// TestLiteHeader checks that Create and Stream both send the header when
// the request asks for Responses Lite, and only then; and that the trace
// shows it, as the body does not.
func TestLiteHeader(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get(ResponsesLiteHeader))
		http.Error(w, `{"error":{"message":"stop here","type":"invalid_request_error"}}`, http.StatusBadRequest)
	}))
	defer srv.Close()
	var trace bytes.Buffer
	c := &Client{BaseURL: srv.URL + "/v1", APIKey: "test-key", Trace: &trace}
	ctx := context.Background()
	req := ResponsesRequest{Model: "m", Input: []Item{UserMessage("hi")}}
	var ae *APIError
	for _, lite := range []bool{true, false} {
		req.ResponsesLite = lite
		if _, err := c.Create(ctx, req); !errors.As(err, &ae) {
			t.Fatalf("Create: %v", err)
		}
		if _, err := c.Stream(ctx, req); !errors.As(err, &ae) {
			t.Fatalf("Stream: %v", err)
		}
	}
	if want := []string{"true", "true", "", ""}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("header %q, want %q", got, want)
	}
	if n := strings.Count(trace.String(), "→ POST /responses  "+ResponsesLiteHeader+": true\n"); n != 2 {
		t.Errorf("trace shows the header %d times, want 2:\n%s", n, trace.String())
	}
}
