package apitest_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestLiveReplay holds the fake server to the real API: a fresh reply,
// streamed from the API, is played back by apitest and must read as the
// same events. TestRecordedStream does it with a recording on every go
// test; this one costs a request, so it runs only with KCODEX_LIVE=1
// (make live), like TestLive in modeltest.
func TestLiveReplay(t *testing.T) {
	if os.Getenv("KCODEX_LIVE") != "1" {
		t.Skip("calls the real API (1 request): set KCODEX_LIVE=1 and OPENAI_API_KEY to run it")
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		t.Fatal("KCODEX_LIVE=1 but OPENAI_API_KEY is not set")
	}
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	name := os.Getenv("KCODEX_LIVE_MODEL")
	if name == "" {
		name = "gpt-6-luna"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	readFile := codexapi.FunctionTool("read_file", "读取工作目录里的一个文本文件，返回全文。",
		json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},`+
			`"required":["path"],"additionalProperties":false}`))
	api := model.Streaming{Client: &codexapi.Client{BaseURL: base, APIKey: key}}
	s, err := api.Stream(ctx, model.Prompt{
		Model: name,
		Input: []codexapi.Item{
			codexapi.DeveloperMessage("先用一句话说你要看哪个文件，再调用 read_file。"),
			codexapi.UserMessage("go.mod 里写的 Go 版本是多少？"),
		},
		Tools:     []codexapi.Tool{readFile},
		Reasoning: &codexapi.Reasoning{Effort: "low"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := drain(t, s)

	fake := apitest.New(t, modeltest.Reply{Events: want})
	got := events(t, client(fake))
	for i := range max(len(got), len(want)) {
		if g, w := at(got, i), at(want, i); g != w {
			t.Fatalf("event %d of %d/%d:\nplayed back %s\nreal        %s", i, len(got), len(want), g, w)
		}
	}
	t.Logf("%d events from the API, the same when played back", len(want))
}

func drain(t *testing.T, s model.Stream) []codexapi.Event {
	t.Helper()
	defer func() { _ = s.Close() }()
	var out []codexapi.Event
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
}

// TestLiveLite holds the fake to the real API's terms for Responses Lite,
// with two requests: one Lite request as kcodex writes it, which must be
// answered with a call to read_file, named as a plain function; then the
// same with parallel_tool_calls true, which both must refuse with the
// same 400. Lesson 25. KCODEX_LIVE=1, like TestLiveReplay.
func TestLiveLite(t *testing.T) {
	if os.Getenv("KCODEX_LIVE") != "1" {
		t.Skip("calls the real API (2 requests): set KCODEX_LIVE=1 and OPENAI_API_KEY to run it")
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		t.Fatal("KCODEX_LIVE=1 but OPENAI_API_KEY is not set")
	}
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	name := os.Getenv("KCODEX_LIVE_MODEL")
	if name == "" {
		name = "gpt-6-luna"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	p := model.Prompt{
		Model:         name,
		Input:         []codexapi.Item{codexapi.UserMessage("go.mod 里写的 Go 版本是多少？先读文件。")},
		Tools:         []codexapi.Tool{readFile},
		Reasoning:     &codexapi.Reasoning{Effort: "low"},
		ResponsesLite: true,
	}
	api := &codexapi.Client{BaseURL: base, APIKey: key}
	s, err := model.Streaming{Client: api}.Stream(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := model.Collect(s)
	if err != nil {
		t.Fatal(err)
	}
	var called bool
	for _, it := range reply.Output {
		called = called || it.Type == "function_call" && it.Name == "read_file"
	}
	if !called {
		t.Fatalf("no call to read_file in %q", reply.Output)
	}

	yes := true
	refused := func(c *codexapi.Client) *codexapi.APIError {
		req := codexapi.ResponsesRequest{Model: name, Input: p.Input, ParallelToolCalls: &yes, ResponsesLite: true,
			Reasoning: &codexapi.Reasoning{Effort: "low", Context: "all_turns"}}
		_, err := c.Stream(ctx, req)
		var ae *codexapi.APIError
		if !errors.As(err, &ae) {
			t.Fatalf("parallel_tool_calls true: %v, want a 400", err)
		}
		return ae
	}
	api400 := refused(api)
	fake400 := refused(&codexapi.Client{BaseURL: apitest.New(t).URL(), APIKey: "test"})
	if *api400 != *fake400 {
		t.Errorf("refused differently:\napi  %+v\nfake %+v", *api400, *fake400)
	}
}
