package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 96: the conversation made short without being told to.

// window has the session's model take so many tokens, and the conversation made
// short at line; 0: at 90% of the window.
func window(tokens, line int64) func(*Config) {
	return func(c *Config) {
		c.Lookup = func(name string) models.Info {
			return models.Info{Slug: name, ContextWindow: tokens, EffectiveContextWindowPercent: 95, AutoCompactTokenLimit: line}
		}
	}
}

// asksToSum says whether p asks for a summary.
func asksToSum(p model.Prompt) bool {
	last := p.Input[len(p.Input)-1]
	return last.Role == "developer" && len(last.Content) > 0 && strings.Contains(last.Content[0].Text, "compaction_prompt")
}

// sums is a reply with a summary, of a request of n tokens.
func sums(n int) modeltest.Reply {
	return withUsage(modeltest.Items(modeltest.Message("final_answer", handoff)), n)
}

// happened is what a turn reported, one word an event, with what of it was made short.
func happened(evs []Event) []string {
	var out []string
	for _, ev := range evs {
		switch m := ev.Msg.(type) {
		case TurnEvent:
			switch e := m.Event.(type) {
			case engine.Compacting:
				out = append(out, "compacting "+string(e.Phase))
			case engine.Compacted:
				out = append(out, "compacted "+string(e.Phase))
			case engine.RequestSent:
				out = append(out, fmt.Sprint("request ", e.N))
			case engine.Warning:
				out = append(out, "warning")
			case engine.InputRecorded:
				out = append(out, "input "+textOf(e.Item))
			}
		case TurnComplete:
			out = append(out, "complete")
		case TurnAborted:
			out = append(out, "aborted")
		}
	}
	return out
}

func textOf(it codexapi.Item) string {
	if len(it.Content) == 0 {
		return it.Type
	}
	return it.Content[0].Text
}

// hears starts a turn with text, or none if it is "", and returns what it reports, to
// its end.
func hears(t *testing.T, s *Session, text string) (evs []Event) {
	t.Helper()
	r, err := s.StartTurn(t.Context(), text)
	if err != nil || r.TurnID == "" {
		t.Fatalf("StartTurn = %+v, %v", r, err)
	}
	return toEnd(t, s, r.TurnID)
}

func toEnd(t *testing.T, s *Session, id string) (evs []Event) {
	t.Helper()
	for {
		ev := next(t, s)
		if ev.ID != id {
			continue
		}
		evs = append(evs, ev)
		switch ev.Msg.(type) {
		case TurnComplete, TurnAborted:
			return evs
		}
	}
}

// ended is how the turn that reported evs did.
func ended(evs []Event) TurnComplete {
	done, _ := evs[len(evs)-1].Msg.(TurnComplete)
	return done
}

// isAnd says whether items are before, to the last note, and then what the user said.
func isAnd(t *testing.T, items, before []codexapi.Item, said string) bool {
	t.Helper()
	n := len(before)
	return len(items) == n+1 && onFile(t, items[:n]) == onFile(t, before) && textOf(items[n]) == said
}

func of[E engine.Event](evs []Event) (out []E) {
	for _, ev := range evs {
		if te, ok := ev.Msg.(TurnEvent); ok {
			if e, ok := te.Event.(E); ok {
				out = append(out, e)
			}
		}
	}
	return out
}

// TestBeforeTurn: what the user says takes the conversation over the line. What was
// there before is summed up, without a word of what they said; that comes after the
// summary, as they said it, and is what the model answers. A token less, and nothing
// happens.
func TestBeforeTurn(t *testing.T) {
	const asks = "接着把 b 也改了"
	const counted = 1500 // worked's
	more := tokencount.Item(codexapi.UserMessage(asks))
	for _, tt := range []struct {
		name string
		line int64
		over bool
	}{{"under", counted + more + 1, false}, {"on the line", counted + more, true}} {
		t.Run(tt.name, func(t *testing.T) {
			replies := []modeltest.Reply{withUsage(modeltest.Answer("好。"), 400)}
			if tt.over {
				replies = append([]modeltest.Reply{sums(1700)}, replies...)
			}
			s, m, path := worked(t, window(100_000, tt.line), replies...)
			before := s.history.ForPrompt()
			evs := hears(t, s, asks)
			if done := ended(evs); done.Err != nil || done.Result.LastMessage != "好。" || done.Result.Requests != len(replies) {
				t.Fatalf("TurnComplete %+v", done)
			}
			ps := m.Prompts()
			if !tt.over {
				if got, want := happened(evs), []string{"request 1", "complete"}; !slices.Equal(got, want) {
					t.Errorf("events %q, want %q", got, want)
				}
				return
			}
			if got, want := happened(evs), []string{"compacting pre_turn", "request 1", "compacted pre_turn", "request 2", "complete"}; !slices.Equal(got, want) {
				t.Errorf("events %q, want %q", got, want)
			}
			c := of[engine.Compacting](evs)[0]
			if c.Line != tt.line || c.Counted != tt.line || c.Size.Total() != tt.line || c.Size.Window != 95_000 {
				t.Errorf("Compacting %+v", c)
			}
			if sum := ps[2]; !asksToSum(sum) || len(sum.Input) != len(before)+1 || !hasPrefix(t, sum.Input, before) {
				t.Errorf("the summary is asked for with %q", describeItems(sum.Input))
			}
			in := ps[3].Input
			if at := fragment.Last(in, fragment.ConversationSummary); at != len(in)-2 || textOf(in[len(in)-1]) != asks {
				t.Errorf("the turn asks with %q", describeItems(in))
			}
			if _, saved := fromFile(t, path); saved != now(t, s) || s.window != 1 {
				t.Errorf("the file has\n%s\nwindow %d", saved, s.window)
			}
			if s.last.first != 390 || s.last.tokens != 400 {
				t.Errorf("last %+v", s.last)
			}
		})
	}
}

// TestBeforeTurnFails: whatever comes of the summary, nothing is lost: neither what was
// there, nor what the user has just said; not in memory, and not in the file. The turn
// says so, and the next one goes on from there.
func TestBeforeTurnFails(t *testing.T) {
	quota := &codexapi.APIError{StatusCode: 429, Code: "insufficient_quota", Message: "no money"}
	for _, tt := range []struct {
		name     string
		reply    modeltest.Reply
		requests int
	}{
		{"nothing in it", modeltest.Items(), 3},
		{"only a call", modeltest.Calls(modeltest.Call("call_9", "lookup", `{}`)), 3},
		{"the quota is used up", modeltest.Fail(quota), 1},
		{"too long for the server", modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"}), 1},
		{"no network", modeltest.Fail(errors.New("connection refused")), 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m, path := worked(t, window(100_000, 1500), append(slices.Repeat([]modeltest.Reply{tt.reply}, tt.requests), sums(1600), withUsage(modeltest.Answer("好。"), 400))...)
			before, last := s.history.ForPrompt(), s.last
			done := ended(hears(t, s, "第二件"))
			if done.Err == nil || !strings.Contains(done.Err.Error(), "is as it was") || done.Result.Requests != tt.requests {
				t.Fatalf("TurnComplete %+v", done)
			}
			if items := s.history.ForPrompt(); !isAnd(t, items, before, "第二件") || s.last != last || s.window != 0 {
				t.Errorf("the conversation is %q, last %+v, window %d", describeItems(items), s.last, s.window)
			}
			if _, saved := fromFile(t, path); saved != now(t, s) {
				t.Errorf("the file has\n%s", saved)
			}
			if tt.name == "the quota is used up" && !errors.Is(done.Err, error(quota)) {
				t.Errorf("%v is not the server's", done.Err)
			}
			if done := ended(hears(t, s, "再来")); done.Err != nil {
				t.Fatal(done.Err)
			}
			ps := m.Prompts()
			if in := ps[len(ps)-1].Input; !slices.ContainsFunc(in, func(it codexapi.Item) bool { return textOf(it) == "第二件" }) {
				t.Errorf("the next turn asks with %q", describeItems(in))
			}
		})
	}
}

// TestBeforeTurnStopped: Esc while the summary is written. What the user said is there,
// and the marker, for the turn they started is stopped.
func TestBeforeTurnStopped(t *testing.T) {
	g := modeltest.NewGate()
	s, _, path := worked(t, window(100_000, 1500), sums(1600).Hold(1, g))
	before := s.history.ForPrompt()
	r, err := s.StartTurn(t.Context(), "第二件")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if _, saved := fromFile(t, path); !strings.Contains(saved, "第二件") { // were the process to die now
		t.Errorf("the file has\n%s", saved)
	}
	submit(t, s, Interrupt{})
	evs := toEnd(t, s, r.TurnID)
	if _, ok := evs[len(evs)-1].Msg.(TurnAborted); !ok {
		t.Fatalf("the turn ended with %+v", evs[len(evs)-1])
	}
	items := s.history.ForPrompt()
	if !isAnd(t, items[:len(items)-1], before, "第二件") || s.window != 0 {
		t.Errorf("the conversation is %q", describeItems(items))
	}
	if k, _ := fragment.KindOf(items[len(items)-1]); k != fragment.TurnAborted {
		t.Errorf("no marker: %+v", items[len(items)-1])
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Errorf("the file has\n%s", saved)
	}
}

// TestRestoreFirst: a session read back from its file knows what the first request had
// since the conversation was last made short.
func TestRestoreFirst(t *testing.T) {
	s, _, path := worked(t, window(100_000, 1500), sums(1700), withUsage(modeltest.Answer("好。"), 400), withUsage(modeltest.Answer("好。"), 500))
	hears(t, s, "再来")
	hears(t, s, "还有")
	if r, _ := fromFile(t, path); r.last != s.last || r.last.first != 390 {
		t.Errorf("last %+v, want %+v", r.last, s.last)
	}
}
