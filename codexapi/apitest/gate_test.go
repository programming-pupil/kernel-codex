package apitest_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// gated runs f at both layers, each with a gate of its own in the first
// reply: before event at, the reply waits for the test.
func gated(t *testing.T, at int, first modeltest.Reply, rest []modeltest.Reply,
	f func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, prompts func() []model.Prompt)) {
	for _, layer := range []string{"model", "http"} {
		t.Run(layer, func(t *testing.T) {
			g := modeltest.NewGate()
			script := append([]modeltest.Reply{first.Hold(at, g)}, rest...)
			var m model.Model
			var prompts func() []model.Prompt
			if layer == "model" {
				fake := modeltest.New(t, script...)
				m, prompts = fake, fake.Prompts
			} else {
				s := apitest.New(t, script...)
				m, prompts = client(s), s.Prompts
			}
			a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake"})
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(context.Background())
			defer func() { _ = s.Close() }()
			f(t, s, g, prompts)
		})
	}
}

type ran struct {
	res kcodex.Result
	err error
}

func run(ctx context.Context, s *kcodex.Session, prompt string) <-chan ran {
	done := make(chan ran, 1)
	go func() {
		res, err := s.Run(ctx, prompt, nil)
		done <- ran{res, err}
	}()
	return done
}

func await(t *testing.T, done <-chan ran) ran {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("the turn did not end")
		return ran{}
	}
}

// The user stops the turn while the reply is half out: Created is in, the
// answer is not. The turn ends interrupted, and the next request carries
// the interrupted marker. At the HTTP layer the request is hung up on.
func TestInterruptAtGate(t *testing.T) {
	gated(t, 1, modeltest.Answer("写到一半"), []modeltest.Reply{modeltest.Answer("好的。")},
		func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, prompts func() []model.Prompt) {
			ctx, cancel := context.WithCancel(context.Background())
			done := run(ctx, s, "讲个长故事")
			g.Wait(t)
			cancel()
			if r := await(t, done); !errors.Is(r.err, kcodex.ErrInterrupted) {
				t.Fatalf("err = %v, want ErrInterrupted", r.err)
			}
			if r := await(t, run(context.Background(), s, "算了")); r.err != nil {
				t.Fatal(r.err)
			}
			p := prompts()
			if len(p) != 2 || !slices.ContainsFunc(p[1].Input, isMarker) {
				t.Errorf("request 2 carries no interrupted marker: %d requests", len(p))
			}
		})
}

func isMarker(it codexapi.Item) bool {
	return it.Role == "user" && len(it.Content) > 0 && strings.HasPrefix(it.Content[0].Text, "<turn_aborted>")
}

// The user steers in while the reply is half out. With instant interrupt
// (the facade's default) the turn stops waiting for that reply and sends
// the steered input at once: the gate is never opened.
func TestSteerAtGate(t *testing.T) {
	gated(t, 1, modeltest.Answer("写到一半"), []modeltest.Reply{modeltest.Answer("改讲短的。")},
		func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, prompts func() []model.Prompt) {
			done := run(context.Background(), s, "讲个长故事")
			g.Wait(t)
			if err := s.Steer(context.Background(), "讲短一点"); err != nil {
				t.Fatal(err)
			}
			r := await(t, done)
			if r.err != nil || r.res.LastMessage != "改讲短的。" || r.res.Requests != 2 {
				t.Fatalf("Run = %+v, %v", r.res, r.err)
			}
			p := prompts()
			last := p[len(p)-1].Input
			if got := last[len(last)-1]; got.Role != "user" || got.Content[0].Text != "讲短一点" {
				t.Errorf("request 2 ends with %+v", got)
			}
		})
}
