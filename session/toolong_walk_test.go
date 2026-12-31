package session

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// TestTooLongWalk: any window, whatever kcodex takes it for; a server that counts more
// than kcodex does; rounds that are larger than all of the window; summaries that go
// wrong. Lesson 97. Whatever comes of it,
//
//   - every request can be read: no call without its output, no output without its call;
//   - what the user said last is in every request that is to answer it;
//   - the server finds no more than four requests in a row too long, and then the turn ends;
//   - what is left out is left out of that one request: the conversation says nothing of it,
//     and the file has what the session has;
//   - with a server that takes everything again, the session goes on.
func TestTooLongWalk(t *testing.T) {
	var short, refusals atomic.Int64
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(40) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewPCG(seed, 97))
				limit := 9_000 + r.Int64N(40_000)
				counts := 100 + r.Int64N(30) // of the server's tokens, for 100 of kcodex's
				told := r.IntN(3) == 0
				asked, row, worst := "", 0, 0
				m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
					if err := modeltest.PairingError(p.Input); err != nil {
						t.Errorf("request %d: %v", n, err)
					}
					summing := asksToSum(p)
					if !summing && !slices.ContainsFunc(p.Input, func(it codexapi.Item) bool { return textOf(it) == asked }) {
						t.Errorf("request %d has not %.30q in it: %q", n, asked, describeItems(p.Input))
					}
					size := (tokencount.Items(p.Input) + tokencount.Tools(p.Tools)) * counts / 100
					if limit > 0 && size > limit {
						row++
						refusals.Add(1)
						worst = max(worst, row)
						words := "Your input exceeds the context window of this model."
						if told {
							words = fmt.Sprintf("This model's maximum context length is %d tokens. However, your prompt contains %d input tokens, which exceeds this limit even without any output tokens.", limit, size)
						}
						return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: words})
					}
					row = 0
					cost := func(reply modeltest.Reply) modeltest.Reply { return withUsage(reply, int(size)) }
					if summing {
						switch r.IntN(8) {
						case 0:
							return cost(modeltest.Items())
						case 1:
							return cost(modeltest.Items(modeltest.Message("final_answer", aSummary+strings.Repeat("很长\n", r.IntN(800)))))
						}
						return cost(sums(int(size)))
					}
					if r.IntN(3) == 0 {
						return cost(modeltest.Answer("好。"))
					}
					var calls []codexapi.Item
					for i := range 1 + r.IntN(4) {
						calls = append(calls, modeltest.Call(fmt.Sprintf("call_%d_%d", n, i), "lookup", fmt.Sprintf(`{"q":"%d"}`, n)))
					}
					return cost(modeltest.Calls(calls...))
				})
				cfg := config(m)
				cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return lines(r.IntN(12_000)) }
				switch r.IntN(3) {
				case 0:
					window(272_000, 0)(&cfg)
				case 1:
					window(limit, 0)(&cfg)
				}
				cfg.Rollout = newRollout(t, t.TempDir(), nil)
				s := Start(t.Context(), cfg)
				defer func() { _ = s.ShutdownAndWait(context.Background()) }()
				turn := func(i int) error {
					asked = fmt.Sprintf("第 %d 件。%s", i, strings.Repeat("说明", r.IntN(800)))
					row, worst = 0, 0
					evs := hears(t, s, asked)
					for _, ev := range evs {
						if te, ok := ev.Msg.(TurnEvent); ok {
							if _, ok := te.Event.(engine.Compacted); ok {
								short.Add(1)
							}
						}
					}
					if worst > 1+len(squeezes) {
						t.Errorf("%d requests in a row were too long: %q", worst, happened(evs))
					}
					for _, it := range s.history.ForPrompt() {
						if k, _ := fragment.KindOf(it); k == fragment.LeftOut || strings.Contains(textOf(it)+it.Output, "left out of this request") {
							t.Fatalf("the conversation has %.200q", textOf(it)+it.Output)
						}
					}
					if _, saved := fromFile(t, cfg.Rollout.Path()); saved != now(t, s) {
						t.Fatalf("the file has\n%s\nwant\n%s", saved, now(t, s))
					}
					return ended(evs).Err
				}
				for i := range 8 {
					err := turn(i)
					var full *NoRoomError
					if err != nil && !errors.As(err, &full) && !strings.Contains(err.Error(), "is as it was") && !strings.Contains(err.Error(), "does not help") {
						t.Fatal(err)
					}
				}
				limit = 0
				for i := range 3 { // it may be that one summary goes wrong, and one is too long
					if err := turn(100 + i); err == nil {
						return
					} else if i == 2 {
						t.Errorf("the server takes everything, and the session does not go on: %v", err)
					}
				}
			})
		}
	})
	if short.Load() < 100 || refusals.Load() < 50 {
		t.Errorf("made short %d times, refused %d times: the walks go nowhere near", short.Load(), refusals.Load())
	}
}
