package main

import (
	"context"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
)

// TestDialChat: a provider that speaks Chat Completions gets model.Chat,
// on the same client as any other: its address, its key, a name for each
// request. Lesson 31.
func TestDialChat(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("好。"))
	srv.Chat()
	noEnv := func(string) (string, bool) { return "", false }
	m, err := dial(provider.Info{Name: "corp", BaseURL: srv.URL(), WireAPI: "chat", ExperimentalBearerToken: "test-token-1"}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.(model.Chat); !ok {
		t.Fatalf("dial made a %T, want model.Chat", m)
	}
	s, err := m.Stream(context.Background(), model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("你好")}})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := model.Collect(s)
	if err != nil || reply.FinalAnswer() != "好。" {
		t.Fatalf("%v, %v", reply, err)
	}
	r := srv.Requests()[0]
	if r.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-token-1" ||
		r.Header.Get(codexapi.ClientRequestIDHeader) == "" {
		t.Errorf("sent to %s, Authorization %q, request id %q", r.Path, r.Header.Get("Authorization"),
			r.Header.Get(codexapi.ClientRequestIDHeader))
	}
	m, err = dial(provider.Info{Name: "corp", BaseURL: srv.URL(), ExperimentalBearerToken: "test-token-1"}, noEnv)
	if _, ok := m.(model.Streaming); !ok || err != nil {
		t.Errorf("no wire_api: %T, %v; want model.Streaming", m, err)
	}
}

// TestExecChat: exec on a provider that speaks Chat Completions, set in
// config.toml. The model is one no catalog knows, the summary asked for:
// exec warns that the API has none, asks for none, and answers.
func TestExecChat(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	api.Chat()
	code, stdout, stderr := execTo(t, `model = "deepseek-flash"
model_provider = "corp"
model_reasoning_summary = "auto"

[model_providers.corp]
name = "Corp"
base_url = "`+api.URL()+`"
wire_api = "chat"
experimental_bearer_token = "test-token-1"
`, nil)
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	want := `kcodex: warning: model_reasoning_summary = "auto" is ignored: the Chat Completions API has no summaries of the reasoning`
	if !strings.Contains(stderr, want+"\n") {
		t.Errorf("no warning about the summary:\n%s", stderr)
	}
	if r := api.Requests()[0]; r.Path != "/v1/chat/completions" || r.Chat == nil || r.Chat.Model != "deepseek-flash" {
		t.Errorf("sent to %s: %+v", r.Path, r.Chat)
	}
	if p := api.Prompts()[0]; p.Reasoning != nil && p.Reasoning.Summary != "" {
		t.Errorf("asked for summary %q", p.Reasoning.Summary)
	}
}
