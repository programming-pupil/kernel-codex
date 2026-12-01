package session

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 14: with InstantInterrupt, input steered into a turn stops it
// waiting for the reply on its way.

// writing is a model still writing its first reply: that reply's stream
// gives all but Completed, then holds until the test lets it finish, or
// the stream is closed. The context of each stream goes to ctxs.
type writing struct {
	*modeltest.Model
	ctxs   chan context.Context
	finish chan struct{} // closed to let the first reply finish
}

func newWriting(m *modeltest.Model) *writing {
	return &writing{Model: m, ctxs: make(chan context.Context, 10), finish: make(chan struct{})}
}

func (w *writing) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s, err := w.Model.Stream(ctx, p)
	if err != nil {
		return nil, err
	}
	w.ctxs <- ctx
	if len(w.Prompts()) > 1 {
		return s, nil
	}
	return &holding{Stream: s, ctx: ctx, finish: w.finish}, nil
}

type holding struct {
	model.Stream
	ctx    context.Context
	finish <-chan struct{}
}

func (h *holding) Recv() (codexapi.Event, error) {
	ev, err := h.Stream.Recv()
	if _, last := ev.(codexapi.Completed); last {
		select {
		case <-h.finish:
		case <-h.ctx.Done():
			return nil, h.ctx.Err()
		}
	}
	return ev, err
}

// TestInstantInterrupt: the user steers in while the model is still
// writing. On, the turn stops waiting: the reply's stream is closed, the
// commentary that came stays, and the next request carries the input at
// once. Off, the input waits until the reply is whole, as before.
func TestInstantInterrupt(t *testing.T) {
	for _, on := range []bool{true, false} {
		name := map[bool]string{true: "on", false: "off"}[on]
		t.Run(name, func(t *testing.T) {
			m := newWriting(modeltest.New(t,
				modeltest.Items(modeltest.Message("commentary", "我先列个提纲，再一节节写。")),
				modeltest.Answer("盒子是装东西的。"),
			))
			cfg := config(m)
			cfg.Engine.Process = engine.Streaming
			cfg.InstantInterrupt = on
			s := Start(t.Context(), cfg)
			next(t, s) // SessionConfigured
			if _, err := s.StartTurn(t.Context(), "写一篇 600 字的文章，讲讲盒子。"); err != nil {
				t.Fatal(err)
			}
			stream1 := within(t, "request 1", func() context.Context { return <-m.ctxs })
			for _, want := range []string{"1 session.TurnStarted", "1 engine.RequestSent", "1 engine.ItemReceived"} {
				if got := describe(next(t, s)); got != want {
					t.Fatalf("event %q, want %q", got, want)
				}
			}
			r, err := s.StartOrSteer(t.Context(), "别写了，一句话讲完。")
			if err != nil || !r.Steered {
				t.Fatalf("StartOrSteer = %+v, %v; want steered into turn 1", r, err)
			}
			want := []string{
				"1 engine.Preempted",
				"1 engine.InputRecorded", "1 engine.RequestSent", "1 engine.ItemReceived", "1 engine.ReplyReceived",
				"1 session.TurnComplete",
			}
			if on {
				within(t, "stream 1 closed", func() struct{} { return <-stream1.Done() })
			} else {
				select {
				case <-stream1.Done():
					t.Fatal("stream 1 closed with InstantInterrupt off")
				case <-time.After(50 * time.Millisecond):
				}
				close(m.finish)
				want = append([]string{"1 engine.ReplyReceived"}, want[1:]...)
			}
			if got := upTo(t, s, "1"); !slices.Equal(got, want) {
				t.Errorf("events:\n got %q\nwant %q", got, want)
			}
			got := items(m.Prompts()[1].Input)
			wantIn := []string{"developer 回答只用一句话。", "user 写一篇 600 字的文章，讲讲盒子。",
				"assistant 我先列个提纲，再一节节写。", "user 别写了，一句话讲完。"}
			if !slices.Equal(got, wantIn) {
				t.Errorf("request 2:\n got %q\nwant %q", got, wantIn)
			}
		})
	}
}

// TestInstantInterruptDuringTool: input steered in once the reply is whole,
// while its call runs, preempts nothing: it waits for the round to end, as
// before. Taking it, the turn takes back the value it left on the buffer's
// arrived, so the request that carries it is not cut short: two requests,
// no Preempted.
func TestInstantInterruptDuringTool(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"session"}`)),
		modeltest.Answer("测试文件有 9 个。"),
	)
	cfg := config(m)
	cfg.InstantInterrupt = true
	started, release := make(chan struct{}), make(chan struct{})
	cfg.Engine.RunTool = func(_ context.Context, call codexapi.Item) string {
		close(started)
		<-release
		return "found " + call.Arguments
	}
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	if _, err := s.StartTurn(t.Context(), "列出 session 目录里的文件。"); err != nil {
		t.Fatal(err)
	}
	within(t, "the call", func() struct{} { return <-started })
	if r, err := s.StartOrSteer(t.Context(), "只要测试文件。"); err != nil || !r.Steered {
		t.Fatalf("StartOrSteer = %+v, %v; want steered into turn 1", r, err)
	}
	close(release)
	want := []string{
		"1 session.TurnStarted",
		"1 engine.RequestSent", "1 engine.ReplyReceived", "1 engine.ToolStarted", "1 engine.ToolDone",
		"1 engine.InputRecorded", "1 engine.RequestSent", "1 engine.ReplyReceived",
		"1 session.TurnComplete",
	}
	if got := upTo(t, s, "1"); !slices.Equal(got, want) {
		t.Errorf("events:\n got %q\nwant %q", got, want)
	}
}
