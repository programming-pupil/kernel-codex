package session

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 95: a file with the conversation replaced in it.

func fileLineOf(t *testing.T, it rollout.Item) rollout.Line {
	t.Helper()
	b, err := json.Marshal(it.Payload)
	if err != nil {
		t.Fatal(err)
	}
	return rollout.Line{Type: it.Type, Payload: b}
}

func savedOf(t *testing.T, items ...rollout.Item) *rollout.Saved {
	t.Helper()
	saved := &rollout.Saved{Meta: rollout.SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000095"}}
	for _, it := range items {
		saved.Lines = append(saved.Lines, fileLineOf(t, it))
	}
	return saved
}

// used is the token_count line of a reply of n tokens.
func used(n int) rollout.Item {
	it, _ := persisted(Event{Msg: TurnEvent{engine.ReplyReceived{Reply: &codexapi.Response{Usage: &codexapi.Usage{InputTokens: n - 1, OutputTokens: 1, TotalTokens: n}}}}})
	return it
}

// TestRestoreCompacted: the conversation is what the last such line says and
// what came after it. All else the session goes on from is what it was: the
// turns it counted, its settings, what it spent. A call that was left without an
// output before the line is gone with the rest; one after it is answered.
func TestRestoreCompacted(t *testing.T) {
	start := func(id string) rollout.Item {
		it, _ := persisted(Event{ID: id, Msg: TurnStarted{}})
		return it
	}
	before := []rollout.Item{start("1"), filed(codexapi.UserMessage("一")), filed(modeltest.Call("c1", "lookup", "{}")), used(900)}
	once := rollout.Replaced("一次", []codexapi.Item{codexapi.UserMessage("一"), codexapi.UserMessage("摘要一")}, 1, 0)
	after := []rollout.Item{start("3"), filed(codexapi.UserMessage("三")), filed(modeltest.Call("c2", "lookup", "{}"))}
	twice := rollout.Replaced("两次", []codexapi.Item{codexapi.UserMessage("三"), codexapi.UserMessage("摘要二")}, 2, 1)
	broken := rollout.Item{Type: rollout.CompactedLine, Payload: map[string]any{"message": "坏了", "window_number": 7}}
	for _, tt := range []struct {
		name    string
		lines   []rollout.Item
		want    []string
		window  int64
		last    lastTurn
		skipped int
	}{
		{"never", before, []string{"message user 一", "function_call c1", "function_call_output c1 aborted"}, 0, lastTurn{tokens: 900, items: 3, first: 899}, 0},
		{"once", append(slices.Clip(before), once), []string{"message user 一", "message user 摘要一"}, 1, lastTurn{}, 0},
		{"and on", append(append(slices.Clip(before), once), after...),
			[]string{"message user 一", "message user 摘要一", "message user 三", "function_call c2", "function_call_output c2 aborted"}, 1, lastTurn{}, 0},
		{"and counted", append(append(slices.Clip(before), once), used(70), after[1]),
			[]string{"message user 一", "message user 摘要一", "message user 三"}, 1, lastTurn{tokens: 70, items: 2, first: 69}, 0},
		{"twice", append(append(append(slices.Clip(before), once), after...), twice), []string{"message user 三", "message user 摘要二"}, 2, lastTurn{}, 0},
		{"a line that says nothing", append(append(slices.Clip(before), once), broken), []string{"message user 一", "message user 摘要一"}, 1, lastTurn{}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := Restore(savedOf(t, tt.lines...))
			if got := describeItems(r.items); !slices.Equal(got, tt.want) {
				t.Errorf("history %q\nwant %q", got, tt.want)
			}
			if r.dropped != int(max(tt.window-1, 0)) {
				t.Errorf("%d of the user's messages dropped, window %d", r.dropped, r.window)
			}
			if r.window != tt.window || r.last != tt.last || r.skipped != tt.skipped {
				t.Errorf("window %d, last %+v, skipped %d; want %d, %+v, %d", r.window, r.last, r.skipped, tt.window, tt.last, tt.skipped)
			}
			spent := 900 // what was spent before is spent
			if tt.name == "and counted" {
				spent += 70
			}
			if got := r.spent.Sum().Usage().Total; int(got) != spent || r.turns < 1 {
				t.Errorf("spent %d, turns %d; want %d", got, r.turns, spent)
			}
		})
	}
}

// TestRestoreCompactedQuestion: a question that waits is in the short conversation
// with its output (Lesson 99), which is an output, though the line it had of its own
// cannot be read any more: a second one, "aborted", would have the API refuse all
// that follows.
func TestRestoreCompactedQuestion(t *testing.T) {
	c := modeltest.Call("c1", "request_user_input_async", `{"questions":[{"title":"删吗？"}]}`)
	short := []codexapi.Item{codexapi.UserMessage("一"), c, codexapi.ToolOutput(c, `{"accepted":true}`), fragment.New(fragment.ConversationSummary, "摘要")}
	r := Restore(savedOf(t, filed(codexapi.UserMessage("一")), filed(c), rollout.Replaced("摘要", short, 1, 0)))
	if len(r.items) != len(short) || len(r.Aborted()) != 0 || len(r.Questions()) != 1 {
		t.Errorf("%d items, aborted %q, open %+v; want %d, none, one", len(r.items), r.Aborted(), r.Questions(), len(short))
	}
}
