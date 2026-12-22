package main

import (
	"context"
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
