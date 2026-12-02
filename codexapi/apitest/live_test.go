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
