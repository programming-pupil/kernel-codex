package engine_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestPause: a turn that pauses after a round has the round's results in its
// history, and has not taken what came in. It goes on as if it had not paused:
// the numbers go on, past those of whoever asked the model meanwhile; the
// server's token is the same one; the tool_choice that made the model call has
// done so. Lesson 96.
func TestPause(t *testing.T) {
	first := modeltest.Calls(open("call_1", "A"))
	first.Header = http.Header{}
	first.Header.Set(codexapi.TurnStateHeader, "way-7")
	first.Header.Set(codexapi.ServerModelHeader, "gpt-other")
	second := modeltest.Answer("A 里有一张纸条。")
	second.Header = http.Header{codexapi.ServerModelHeader: {"gpt-other"}}
	m := modeltest.New(t, first, second)
	cfg, _ := newTurn(m)
	cfg.ToolChoice = &codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}
	var box inbox
	cfg.Pending = box.take
	var numbers []int
	rerouted := 0
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.RequestSent:
			numbers = append(numbers, ev.N)
		case engine.Rerouted:
			rerouted++
		}
	}
	asked := 0
	cfg.Pause = func() bool { asked++; box.put("快一点"); return true }

	h := newHistory()
	res, err := engine.RunTurn(context.Background(), cfg, h, "A 里有什么？")
	if err != nil || res.Paused == nil {
		t.Fatalf("%+v, %v; want a pause", res, err)
	}
	if res.Requests != 1 || res.Paused.Requests != 1 || asked != 1 || box.left() != 1 {
		t.Errorf("%d requests, %d in Paused, asked %d times, %d waiting; want 1 each", res.Requests, res.Paused.Requests, asked, box.left())
	}
	if items := h.ForPrompt(); !items[len(items)-1].IsToolOutput() {
		t.Errorf("the turn paused with %+v last, not the result", items[len(items)-1])
	}

	other := &history.History{} // another conversation takes the place of the one before
	other.Record(codexapi.UserMessage("前面说到：在看 A。"))
	cfg.From = res.Paused
	cfg.From.Requests += 2 // two were sent meanwhile
	cfg.Pause = func() bool { t.Error("asked before the first request it goes on with"); return true }
	res, err = engine.RunTurn(context.Background(), cfg, other, "")
	if err != nil || res.Paused != nil || res.Requests != 4 || res.LastMessage == "" {
		t.Errorf("%+v, %v; want the answer, after 4 requests", res, err)
	}
	if !slices.Equal(numbers, []int{1, 4}) {
		t.Errorf("requests %v; want 1 and 4", numbers)
	}
	if rerouted != 1 {
		t.Errorf("told %d times that another model answers; want once a turn", rerouted)
	}
	ps := m.Prompts()
	if choiceText(ps[0].ToolChoice) != `"required"` || ps[1].ToolChoice != nil {
		t.Errorf("tool_choice %s, then %s; want required, then none", choiceText(ps[0].ToolChoice), choiceText(ps[1].ToolChoice))
	}
	if got := m.TurnStates(); !slices.Equal(got, []string{"", "way-7"}) {
		t.Errorf("tokens %q; want the one the server gave the turn before it paused", got)
	}
	if got := says(ps[1].Input); !slices.Equal(got, []string{"user 前面说到：在看 A。", "user 快一点"}) {
		t.Errorf("it went on with %q; want the other conversation, and what came in", got)
	}
}
