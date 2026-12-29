package kcodex

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 33.

// wsAgent is an Agent whose sessions share one WebSocket, at api.
func wsAgent(t *testing.T, api *apitest.Server, warm bool) (*Agent, *model.WebSocket) {
	t.Helper()
	client := &codexapi.Client{BaseURL: api.URL(), APIKey: "test"}
	m := &model.WebSocket{Client: client, HTTP: model.Streaming{Client: client}}
	t.Cleanup(func() { _ = m.Close() })
	a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Instructions: "rules", Prewarm: warm})
	if err != nil {
		t.Fatal(err)
	}
	return a, m
}

// warmedUp checks the requests from the first after handshake on: a
// warmup with the input warm, then a request that carries on from it with
// the input next alone.
func warmedUp(t *testing.T, reqs []apitest.Request, warm, next int) {
	t.Helper()
	if len(reqs) != 3 || !reqs[0].Handshake {
		t.Fatalf("requests %+v: want a handshake, a warmup, a request", reqs)
	}
	w, r := reqs[1], reqs[2]
	if !w.Warmup || len(w.Input) != warm {
		t.Fatalf("warmup %+v: want %d items, generate false", w, warm)
	}
	if r.Warmup || !strings.HasPrefix(r.PreviousResponseID, "resp_warm_") || len(r.Input) != next {
		t.Fatalf("request after the warmup %+v: want it to carry on from the warmup with %d items", r, next)
	}
}

// TestPrewarmOnStart: with Config.Prewarm, a session warms its model up
// as it starts, and its first turn carries on from the warmup: the
// developer message went ahead, and the tools (Lesson 85); the turn sends the
// user's alone.
func TestPrewarmOnStart(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	a, _ := wsAgent(t, api, true)
	ctx := context.Background()
	s := a.Start(ctx)
	defer s.Close()
	res, err := s.Run(ctx, "说好", nil)
	if err != nil || res.LastMessage != "好。" {
		t.Fatalf("Run: %q, %v", res.LastMessage, err)
	}
	warmedUp(t, api.Requests(), 2, 1)
}

// TestNoPrewarmByDefault: without Config.Prewarm, nothing goes ahead.
func TestNoPrewarmByDefault(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	a, _ := wsAgent(t, api, false)
	ctx := context.Background()
	s := a.Start(ctx)
	defer s.Close()
	if _, err := s.Run(ctx, "说好", nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range api.Requests() {
		if r.Warmup {
			t.Fatalf("a warmup was sent: %+v", api.Requests())
		}
	}
}

// TestPrewarmIdle: the server has closed the connection while the session
// was idle; Session.Prewarm opens another and sends the whole history
// ahead, and the next turn carries on from it.
func TestPrewarmIdle(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"), modeltest.Answer("又好。"))
	a, m := wsAgent(t, api, false)
	ctx := context.Background()
	s := a.Start(ctx)
	defer s.Close()
	if _, err := s.Run(ctx, "说好", nil); err != nil {
		t.Fatal(err)
	}
	api.CloseWebsockets()
	deadline := time.Now().Add(2 * time.Second)
	for m.Prewarmed() {
		if time.Now().After(deadline) {
			t.Fatal("still warm after the server closed the connection")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.Prewarm(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(ctx, "再说一次", nil); err != nil {
		t.Fatal(err)
	}
	reqs := api.Requests()
	if len(reqs) != 5 {
		t.Fatalf("requests %+v: want 5", reqs)
	}
	// rules, tools, 说好, 好。 ahead; 再说一次 after.
	warmedUp(t, reqs[2:], 4, 1)
}

// TestPrewarmClosed: a closed session takes no warmup.
func TestPrewarmClosed(t *testing.T) {
	api := apitest.New(t)
	a, _ := wsAgent(t, api, false)
	s := a.Start(context.Background())
	_ = s.Close()
	if err := s.Prewarm(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Prewarm on a closed session: %v, want ErrClosed", err)
	}
}
