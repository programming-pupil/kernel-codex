package kcodex_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 96: a conversation made short by itself, again and again.

// TestWalkDropped: how many of the user's messages are not there any more adds up,
// whichever of the three times it is made short at: each time, those kept and those
// that are not are all the user has said by then. So it is once the session is closed
// and resumed, forked, and taken back some turns, to before a summary, too.
func TestWalkDropped(t *testing.T) {
	phases := map[engine.Phase]int{}
	after := map[string]int{} // made short with some left out, by what was done last
	for seed := range uint64(15) {
		r := rand.New(rand.NewPCG(seed, 96))
		calls := 0
		m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
			switch {
			case p.Meta.Kind == model.KindCompaction:
				return modeltest.Answer(summary)
			case calls > 0:
				calls--
				return modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "look", `{}`))
			}
			return modeltest.Answer(strings.Repeat("端口是 7311。", 20+r.IntN(150)))
		})
		look := kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "look", Description: "Looks into the till.", Parameters: []byte(`{"type":"object","properties":{}}`)},
			func(context.Context, struct{}) (string, error) {
				return strings.Repeat("2031-05-05 17:02:00 id=50231 store=S02 fen=4747\n", 1+r.IntN(60)), nil
			})
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6.2-sol", Instructions: "你是跑堂。", Tools: []kcodex.Tool{look}, SessionsDir: filepath.Join(t.TempDir(), "sessions")}
		cfg.ModelOverrides.ContextWindow = 8_000 // room for about 2,000 tokens of the user's words
		cfg.AutoCompact.AfterTurn = int(seed%3) * 35
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(t.Context())
		turns, did := 0, "nothing"
		for step := range 30 {
			old := s
			switch op := r.IntN(8); {
			case turns == 0:
			case op == 0:
				did = "a resume"
				_ = s.Close()
				s, err = a.ResumeID(t.Context(), s.ID())
			case op == 1:
				did = "a fork"
				s, err = a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Copy: r.IntN(2) == 0})
				_ = old.Close()
			case op == 2:
				did = "a rollback"
				n := 1 + r.IntN(min(turns, 4))
				s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: n})
				_ = old.Close()
				turns -= n
			}
			if err != nil {
				t.Fatalf("seed %d, step %d: %s: %v", seed, step, did, err)
			}
			calls = r.IntN(4)
			_, err := s.Run(t.Context(), fmt.Sprintf("第 %d 句。", step)+strings.Repeat("改这里，别动那里。", 20+r.IntN(80)), func(ev kcodex.Event) {
				c, ok := ev.(kcodex.Compacted)
				if !ok {
					return
				}
				all := turns + 1
				if c.Phase == engine.BeforeTurn {
					all = turns // what they have just said is none of those before the summary
				}
				since := 0 // of what came while it was written, that many may be the user's, and stay (Lesson 104)
				if c.Ahead != nil {
					since = c.Ahead.Kept
				}
				if n := c.Said + c.Left; n > all || n < all-since {
					t.Errorf("seed %d, step %d, after %s: made short (%s), %d messages kept and %d not; the user said %d", seed, step, did, c.Phase, c.Said, c.Left, all)
				}
				phases[c.Phase]++
				if c.Left > 0 {
					after[did]++
				}
			})
			if err != nil {
				t.Fatalf("seed %d, step %d, after %s: %v", seed, step, did, err)
			}
			turns++
		}
		_ = s.Close()
	}
	t.Logf("made short %v; with some left out, after %v", phases, after)
	for _, p := range []engine.Phase{engine.BeforeTurn, engine.WithinTurn, engine.AfterTurn} {
		if phases[p] < 10 {
			t.Errorf("made short %d times at %s: too few to say", phases[p], p)
		}
	}
	for _, what := range []string{"a resume", "a fork", "a rollback"} {
		if after[what] < 20 {
			t.Errorf("made short %d times after %s: too few to say", after[what], what)
		}
	}
}
