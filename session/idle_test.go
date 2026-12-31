package session

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 105: the prices of what a session asks for depend on what the server has yet.

// cached is r, of a conversation of total tokens, all of whose input the server has in its cache
// from then on.
func cached(r modeltest.Reply, total int) modeltest.Reply {
	return withUsage(r, total).Completing(func(c *codexapi.Completed) {
		c.Usage.InputTokensDetails.CachedTokens = total / 2
		c.Usage.InputTokensDetails.CacheWriteTokens = c.Usage.InputTokens - total/2
	})
}

// fresh is r, of a conversation of total tokens the server had nothing of.
func fresh(r modeltest.Reply, total int) modeltest.Reply {
	return withUsage(r, total).Completing(func(c *codexapi.Completed) { c.Usage.InputTokensDetails.CacheWriteTokens = c.Usage.InputTokens })
}

func calls(n, total int) modeltest.Reply { return cached(step(n, total), total) }

func answered(text string, total int) modeltest.Reply { return cached(modeltest.Answer(text), total) }

// TestAheadAnswer: near the line, the summary for the next turn is asked for with the answer the
// turn ended with: a model whose last word is the user's answers that, and sums up nothing. So
// nothing is asked while a turn has not yet done anything. The answer stays as it is.
func TestAheadAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{sums: []modeltest.Reply{cached(sums(0), 250_800)}, turns: []modeltest.Reply{
			calls(1, 100_000), answered("有三处要改。", 200_000), calls(2, 249_000), answered("第二处最急。", 250_000),
		}}
		s := atDesk(t, d, nil, window(300_000, 0))
		hears(t, s, "把 a 看一遍")
		same(t, "the turn", aheads(hears(t, s, "哪一处最急？")), []string{"request 1", "request 2", "begun"})
		time.Sleep(time.Second) // it has been asked for
		synctest.Wait()
		last, side := which(t, d.asked, 3).Input, which(t, d.side, 0).Input
		if !isPrefix(last, side) {
			t.Fatalf("the summary is asked for with %q, after %q", order(side), order(last))
		}
		same(t, "after the last request", order(side[len(last):]), []string{"assistant 第二处最急。", "compaction_prompt"})
	})
}

// TestAheadCold: a tool runs for so long, near the line, that the server has dropped the
// conversation by then. The summary for the line is not begun beside the turn's next request, for
// both would be paid in full, but once that has its reply.
func TestAheadCold(t *testing.T) {
	for long, want := range map[time.Duration][]string{
		29 * time.Minute: {"request 1", "request 2", "begun", "request 3", "request 4"},
		31 * time.Minute: {"request 1", "request 2", "request 3", "begun", "request 4"},
	} {
		t.Run(long.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &desk{sums: []modeltest.Reply{cached(sums(0), 1_900).Hold(0, modeltest.NewGate())},
					turns: []modeltest.Reply{fresh(step(1, 1_000), 1_000), calls(2, 1_850), calls(3, 1_900), answered("好了。", 1_950)}}
				s := atDesk(t, d, map[string]func(*Session){"call_2": func(*Session) { time.Sleep(long) }}, nil)
				start, err := s.StartTurn(t.Context(), "把测试全跑一遍")
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Hour)
				same(t, "the turn", aheads(toEnd(t, s, start.TurnID)), want)
			})
		})
	}
}
