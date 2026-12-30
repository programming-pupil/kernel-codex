package engine_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 95: a request whose reply is for kcodex to read.

// TestAsk: the reply comes back, the call in it is not run, what came in stays
// where it waits, and the requests are numbered from where the caller was.
func TestAsk(t *testing.T) {
	m := modeltest.New(t, cutAfter(modeltest.Message("commentary", "先看")), modeltest.Items(modeltest.Message("commentary", "先看看"), open("call_1", "A")))
	cfg, ran := newTurn(m)
	cfg.Retry, cfg.Process = quick, engine.Streaming
	cfg.Pending = func() []codexapi.Item { t.Error("Ask took what came in"); return nil }
	cfg.Remind = func([]codexapi.Item) []codexapi.Item { t.Error("Ask asked for a reminder"); return nil }
	cfg.Retool = func() *engine.Toolset { t.Error("Ask asked for other tools"); return nil }
	var lines []string
	cfg.Notify = timeline(&lines)
	got := bills(t, &cfg)
	input := []codexapi.Item{codexapi.UserMessage("写一份摘要")}
	reply, sent, err := engine.Ask(t.Context(), cfg, 3, input)
	if err != nil || sent != 5 || len(reply.Output) != 2 || reply.OutputText() != "先看看" {
		t.Fatalf("Ask = %+v, %d, %v", reply, sent, err)
	}
	if len(*ran) != 0 {
		t.Errorf("%q were run", *ran)
	}
	if want := []string{"request 4", "retry 1/5 after request 4", "request 5"}; !slices.Equal(lines, want) {
		t.Errorf("timeline %q, want %q", lines, want)
	}
	if b := got(); len(b) != 2 || b[0].Ending != engine.CutOff || b[1].Ending != engine.Whole {
		t.Errorf("bills %+v", b)
	}
	for _, p := range m.Prompts() {
		if len(p.Input) != 1 || len(p.Tools) != 1 {
			t.Errorf("a request with %d items and %d tools", len(p.Input), len(p.Tools))
		}
	}
}

// TestAskFails: no reply without its end, none for a request the server
// refuses, one that hits a limit, a filter that never lets go; and what is
// tried again is, no more often than it may be.
func TestAskFails(t *testing.T) {
	text := modeltest.Message("final_answer", "## Task\n半截")
	stopped := func(code string) modeltest.Reply {
		r := cutAfter(text)
		r.End = &codexapi.StreamError{Event: "response.incomplete", Code: code, Message: "stopped"}
		return r
	}
	refused := &codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded"}
	for name, tt := range map[string]struct {
		reply    modeltest.Reply
		requests int
	}{
		"cut off":     {cutAfter(text), 6},
		"a limit":     {stopped("max_output_tokens"), 1},
		"a filter":    {stopped("content_filter"), 6},
		"not taken":   {modeltest.Fail(refused), 1},
		"server down": {modeltest.Fail(&codexapi.APIError{StatusCode: 500}), 6},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := newTurn(modeltest.New(t, slices.Repeat([]modeltest.Reply{tt.reply}, tt.requests)...))
			cfg.Retry = quick
			bills(t, &cfg)
			reply, sent, err := engine.Ask(t.Context(), cfg, 0, []codexapi.Item{codexapi.UserMessage("写一份摘要")})
			if err == nil || reply != nil || sent != tt.requests {
				t.Errorf("Ask = %+v, %d, %v; want an error after %d requests", reply, sent, err, tt.requests)
			}
		})
	}
}

// TestAskFallsBack: over the Model's other way, once its own is used up.
func TestAskFallsBack(t *testing.T) {
	dropped := modeltest.Fail(errors.New("websocket closed by server before response.completed"))
	m := &twoWays{own: modeltest.New(t, slices.Repeat([]modeltest.Reply{dropped}, 6)...), other: modeltest.New(t, modeltest.Answer("好"))}
	cfg, _ := newTurn(m)
	cfg.Retry = quick
	if reply, sent, err := engine.Ask(t.Context(), cfg, 0, nil); err != nil || sent != 7 || reply.FinalAnswer() != "好" {
		t.Errorf("Ask = %+v, %d, %v", reply, sent, err)
	}
}

// TestAskStopped: while the model writes, and while Ask waits to ask again.
func TestAskStopped(t *testing.T) {
	g := modeltest.NewGate()
	for name, reply := range map[string]modeltest.Reply{
		"while it writes": modeltest.Answer("好").Hold(1, g),
		"while it waits":  modeltest.Fail(&codexapi.APIError{StatusCode: 500}),
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := newTurn(modeltest.New(t, reply))
			ctx, cancel := context.WithCancel(t.Context())
			cfg.Retry = engine.Retry{Max: 5, Wait: func(int) time.Duration { cancel(); return time.Hour }}
			bills(t, &cfg)
			if name == "while it writes" {
				go func() { <-g.Reached(); cancel() }()
			}
			if reply, _, err := engine.Ask(ctx, cfg, 0, nil); !errors.Is(err, context.Canceled) || reply != nil {
				t.Errorf("Ask = %+v, %v", reply, err)
			}
			cancel()
		})
	}
}

// TestAskChecks: a tool_choice the server would refuse is not sent.
func TestAskChecks(t *testing.T) {
	cfg, _ := newTurn(modeltest.New(t))
	cfg.ToolChoice = &codexapi.ToolChoice{Function: "nobody"}
	if _, sent, err := engine.Ask(t.Context(), cfg, 0, nil); err == nil || sent != 0 {
		t.Errorf("Ask = %d, %v", sent, err)
	}
}
