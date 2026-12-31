package session

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 106: how much more goes into the conversation, and who is told.

// TestRemaining: each request says how much more goes in after it: up to the line, with what
// nobody has counted yet guessed at; up to the end of the window, if nothing is made short;
// and that it is not known, of a model whose window nobody knows.
func TestRemaining(t *testing.T) {
	for name, tt := range map[string]struct {
		change  func(*Config)
		of      int64 // what it counts down from
		unknown bool
		then    compact.Then
	}{
		"to the line":      {window(10_000, 0), 9_000, false, compact.SummedUp},
		"a line of theirs": {window(10_000, 4_000), 4_000, false, compact.SummedUp},
		"to the end": {func(c *Config) {
			window(10_000, 0)(c)
			c.AutoCompact.Off = true
		}, 9_500, false, compact.Ends},
		"not known": {func(c *Config) { c.Lookup = func(name string) models.Info { return models.Info{Slug: name} } }, 0, true, compact.SummedUp},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config(modeltest.New(t, step(1, 1_200), answers("好了。", 1_500)))
			cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return "ok" }
			tt.change(&cfg)
			s := Start(t.Context(), cfg)
			t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
			sent := of[engine.RequestSent](hears(t, s, "看一下"))
			if len(sent) != 2 {
				t.Fatalf("%d requests", len(sent))
			}
			for i, e := range sent {
				r := e.Remaining
				if want := tt.of - e.Context.Total(); r.Known == tt.unknown || r.Known && r.Tokens != want || r.Then != tt.then || r.Guessed != e.Context.Estimated {
					t.Errorf("request %d of %+v: %+v, want %d", i+1, e.Context, r, want)
				}
			}
			if e := sent[1]; e.Context.Counted != 1_200 || e.Remaining.Guessed != tokencount.Item(e.Input[len(e.Input)-1]) {
				t.Errorf("after a tool, what it returned is all that is guessed at: %+v", e.Remaining)
			}
		})
	}
}

// TestRemainingOverALowLine: what stays in any case is over the line, so the line has gone up
// (Lesson 96), and there is room up to that again.
func TestRemainingOverALowLine(t *testing.T) {
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		switch {
		case asksToSum(p):
			return weighed(p, modeltest.Items(modeltest.Message("final_answer", "## Task\n"+about(3_000))))
		case n < 9:
			return weighed(p, modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "lookup", `{"q":"a"}`)))
		}
		return weighed(p, modeltest.Answer("好。"))
	})
	cfg := config(m)
	cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return about(100) }
	window(100_000, 2_300)(&cfg)
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	evs := hears(t, s, about(2_000))
	sent := of[engine.RequestSent](evs)
	last := sent[len(sent)-1]
	if len(of[engine.Compacting](evs)) != 1 || last.Context.Total() < 2_300 || last.Remaining.Tokens == 0 {
		t.Errorf("%q: with %d there, %+v", happened(evs), last.Context.Total(), last.Remaining)
	}
}

// reminders are what the model is told of the room, in items: the kind, and the words.
func reminders(items []codexapi.Item) (told []string) {
	for i := range items {
		for _, k := range []fragment.Kind{fragment.ContextReminder, fragment.ContextRoom} {
			for body := range fragment.Said(items[i:i+1], k) {
				told = append(told, string(k)+": "+strings.TrimSpace(body))
			}
		}
	}
	return told
}

// TestTellRemaining: with little left the model is told once, and the words say what happens then.
func TestTellRemaining(t *testing.T) {
	words := func(s string) func(*Config) {
		return func(c *Config) {
			window(100_000, 0)(c)
			look := c.Lookup
			c.Lookup = func(name string) models.Info {
				m := look(name)
				m.ModelMessages.TokenBudget = models.TokenBudgetMessages{ReminderThresholdTokens: 3_000, ReminderMessageTemplate: &s}
				return m
			}
		}
	}
	summedUp := "context_window_reminder: About 5,900 tokens are left in this context window. When it is full, the conversation so far is summed up for you, and you go on with the task from there: there is no need to hurry, or to stop early."
	for name, tt := range map[string]struct {
		change func(*Config)
		used   [3]int // the tokens after each of the first replies
		want   []string
		from   int // the request it is first in
	}{
		"once": {window(100_000, 0), [3]int{80_000, 84_050, 86_000}, []string{summedUp}, 3},
		"with no room to come": {func(c *Config) {
			window(100_000, 0)(c)
			c.AutoCompact.Off = true
		}, [3]int{80_000, 90_050, 91_000}, []string{"context_window_reminder: About 4,900 tokens are left in this context window, and nothing makes room by itself: when it is full, the turn ends where it is. Finish what you are at while there is room, and say what is left to do."}, 3},
		"from where the user said": {func(c *Config) {
			window(100_000, 0)(c)
			c.AutoCompact.Remind = 12_000
		}, [3]int{79_050, 80_000, 81_000}, []string{strings.Replace(summedUp, "5,900", "10,900", 1)}, 2},
		"from where the entry says, in its words": {words("还剩 {n_remaining}，用 `lookup` 接着查。"), [3]int{84_050, 87_050, 88_000}, []string{"context_window_reminder: 还剩 2,900，用 `lookup` 接着查。"}, 3},
		"not in words that name a tool it lacks": {words("只剩 {n_remaining} 了，快用 `notes` 记下来，再调 `functions.new_context`。"), [3]int{84_050, 87_050, 88_000},
			[]string{strings.Replace(summedUp, "5,900", "2,900", 1)}, 3},
		"less of it, by the server's next count, but not much": {window(100_000, 0), [3]int{84_050, 82_000, 78_000}, []string{summedUp}, 2},
		"a lot less": {window(100_000, 0), [3]int{84_050, 82_000, 77_000}, []string{summedUp,
			"context_window_room: There is room in this context window again: about 12,900 tokens are left. What was said of it before does not hold any more."}, 2},
		"nobody knows": {func(c *Config) { c.Lookup = func(name string) models.Info { return models.Info{Slug: name} } }, [3]int{80_000, 84_050, 86_000}, nil, 0},
		"turned off": {func(c *Config) {
			window(100_000, 0)(c)
			c.TellRemaining = false
		}, [3]int{80_000, 84_050, 86_000}, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := modeltest.New(t, step(1, tt.used[0]), step(2, tt.used[1]), step(3, tt.used[2]), answers("好了。", 87_000))
			cfg := config(m)
			cfg.TellRemaining = true
			cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return "ok" }
			tt.change(&cfg)
			s := Start(t.Context(), cfg)
			t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
			hears(t, s, "看一下")
			first := 0
			for i, p := range m.Prompts() {
				if told := reminders(p.Input); len(told) > 0 && first == 0 {
					first = i + 1
				}
			}
			if told := reminders(m.Prompts()[3].Input); !slices.Equal(told, tt.want) || first != tt.from {
				t.Errorf("from request %d on it is told %q\nwant from %d on %q", first, told, tt.from, tt.want)
			}
		})
	}
}

// TestNotToldBeforeOldOutputsGo: once the line is there, the old outputs are made short, and that
// is enough (Lesson 101). So there is room to come, and nothing is said of the little there is.
func TestNotToldBeforeOldOutputsGo(t *testing.T) {
	for shortens, want := range map[bool]bool{true: false, false: true} {
		s, m, _ := archive(t, nil, func(c *Config) {
			window(100_000, 9_000)(c)
			c.TellRemaining, c.ShortenOutputs = true, shortens
		})
		evs := hears(t, s, "12")
		least, told, full := int64(9_000), 0, false
		for _, e := range of[engine.RequestSent](evs) {
			least = min(least, e.Remaining.Tokens)
		}
		for _, p := range m.Prompts() {
			told = max(told, len(reminders(p.Input)))
		}
		for _, e := range of[engine.Shortened](evs) {
			full = full || e.Why == shorten.Full
		}
		if least > 1_100 || told > 0 != want || full != shortens {
			t.Errorf("shortened %v: down to %d left, it is told %d times, and made short at the line: %v", shortens, least, told, full)
		}
	}
}
