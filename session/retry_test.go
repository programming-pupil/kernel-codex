package session

import (
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 15: a turn waiting to send a request again hears input steered
// in, as it does while a reply comes in.

// TestSteerDuringRetryWait: request 1 is rate limited, and the server
// says to come back later. The user steers in while the turn waits. With
// InstantInterrupt the wait ends there: request 2 goes out at once,
// carrying the input, as with Codex (core/tests/suite/pending_input.rs:
// steer_during_stream_retry_skips_backoff). Without it, the input waits
// for the time the server said, and the retry carries it.
func TestSteerDuringRetryWait(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(map[bool]string{true: "on", false: "off"}[on], func(t *testing.T) {
			wait := 300 * time.Millisecond // off: the turn waits it out
			if on {
				wait = time.Minute // on: it never does
			}
			retryAt := time.Now().Add(wait)
			limited := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded",
				Message: "Rate limit reached.", RetryAt: retryAt}
			m := modeltest.New(t, modeltest.Fail(limited), modeltest.Answer("盒子是装东西的。"))
			cfg := config(m)
			cfg.Engine.Retry = engine.Retry{Max: 1}
			cfg.InstantInterrupt = on
			s := Start(t.Context(), cfg)
			next(t, s) // SessionConfigured
			if _, err := s.StartTurn(t.Context(), "盒子是什么？"); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"1 session.TurnStarted", "1 engine.RequestSent", "1 engine.Retrying"} {
				if got := describe(next(t, s)); got != want {
					t.Fatalf("event %q, want %q", got, want)
				}
			}
			r, err := s.StartOrSteer(t.Context(), "简单说就行。")
			if err != nil || !r.Steered {
				t.Fatalf("StartOrSteer = %+v, %v; want steered into turn 1", r, err)
			}
			want := []string{"1 engine.InputRecorded", "1 engine.RequestSent", "1 engine.ReplyReceived", "1 session.TurnComplete"}
			if on {
				want = append([]string{"1 engine.RetryPreempted"}, want...)
			}
			if got := upTo(t, s, "1"); !slices.Equal(got, want) {
				t.Errorf("events:\n got %q\nwant %q", got, want)
			}
			if sent := time.Now(); on == !sent.Before(retryAt) {
				t.Errorf("request 2 went out %v before the time the server said; want it %s", retryAt.Sub(sent),
					map[bool]string{true: "before", false: "after"}[on])
			}
			got := items(m.Prompts()[1].Input)
			wantIn := []string{"developer 回答只用一句话。", "user 盒子是什么？", "user 简单说就行。"}
			if !slices.Equal(got, wantIn) {
				t.Errorf("request 2:\n got %q\nwant %q", got, wantIn)
			}
		})
	}
}
