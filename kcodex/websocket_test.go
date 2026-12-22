package kcodex

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/model"
)

// Lesson 32: with no Model and no BaseURL, the requests go to OpenAI's
// own API over a WebSocket, one for each session; at another BaseURL,
// over HTTP, as before. No request is sent.
func TestWebsocketPerSession(t *testing.T) {
	a, err := New(Config{ModelName: "gpt-6-luna", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s1, s2 := a.Start(ctx), a.Start(ctx)
	defer s1.Close()
	defer s2.Close()
	m1, ok1 := s1.s.Config().Engine.Model.(*model.WebSocket)
	m2, ok2 := s2.s.Config().Engine.Model.(*model.WebSocket)
	if !ok1 || !ok2 || m1 == m2 || m1.HTTP == nil {
		t.Fatalf("models %T and %T: want a WebSocket of each session's own, with HTTP", s1.s.Config().Engine.Model, s2.s.Config().Engine.Model)
	}

	b, err := New(Config{ModelName: "gpt-6-luna", APIKey: "test", BaseURL: "http://127.0.0.1:1/v1"})
	if err != nil {
		t.Fatal(err)
	}
	s3 := b.Start(ctx)
	defer s3.Close()
	if _, ok := s3.s.Config().Engine.Model.(model.Streaming); !ok {
		t.Fatalf("model %T at another BaseURL, want Streaming", s3.s.Config().Engine.Model)
	}
}
