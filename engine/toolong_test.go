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

// TestPausedUnreadable: the same with something in the conversation that the server cannot
// open, whichever it is, in the answer or in the middle of the stream. Lesson 103.
func TestPausedUnreadable(t *testing.T) {
	for _, code := range []string{"compaction_model_incompatible", "invalid_encrypted_content"} {
		for _, no := range []modeltest.Reply{
			modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: code, Message: "no"}),
			{End: &codexapi.StreamError{Code: code, Message: "no"}},
		} {
			m := modeltest.New(t, no, modeltest.Answer("好。"))
			cfg, _ := newTurn(m)
			h := newHistory()
			res, err := engine.RunTurn(context.Background(), cfg, h, "A 里有什么？")
			if err == nil || res.Paused == nil || res.Requests != 1 {
				t.Errorf("%s: %+v, %v; want an error, and where to go on", code, res, err)
				continue
			}
			cfg.From = res.Paused
			if res, err := engine.RunTurn(context.Background(), cfg, h, ""); err != nil || res.LastMessage != "好。" || res.Requests != 2 {
				t.Errorf("%s: %+v, %v", code, res, err)
			}
		}
	}
}

// TestPausedTooLong: the server finds a request of a turn too long. The turn ends with
// that error, and with where it can go on once the conversation is shorter: the numbers go
// on, the server's token is the same one, the tool_choice that made the model call has done
// so. With any other error there is nowhere to go on. Lesson 97.
func TestPausedTooLong(t *testing.T) {
	first := modeltest.Calls(open("call_1", "A"))
	first.Header = http.Header{}
	first.Header.Set(codexapi.TurnStateHeader, "way-7")
	long := modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "too long"})
	m := modeltest.New(t, first, long, modeltest.Answer("A 里有一张纸条。"))
	cfg, _ := newTurn(m)
	cfg.ToolChoice = &codexapi.ToolChoice{Mode: codexapi.ToolChoiceRequired}
	var numbers []int
	cfg.Notify = func(ev engine.Event) {
		if ev, ok := ev.(engine.RequestSent); ok {
			numbers = append(numbers, ev.N)
		}
	}
	h := newHistory()
	res, err := engine.RunTurn(context.Background(), cfg, h, "A 里有什么？")
	if err == nil || res.Paused == nil || res.Requests != 2 || res.Paused.Requests != 2 {
		t.Fatalf("%+v, %v; want an error, and where to go on", res, err)
	}
	if items := h.ForPrompt(); !items[len(items)-1].IsToolOutput() {
		t.Errorf("the turn stopped with %+v last, not the result", items[len(items)-1])
	}

	shorter := &history.History{}
	shorter.Record(codexapi.UserMessage("前面说到：在看 A。"))
	cfg.From = res.Paused
	cfg.From.Requests++ // one was sent meanwhile
	res, err = engine.RunTurn(context.Background(), cfg, shorter, "")
	if err != nil || res.LastMessage != "A 里有一张纸条。" || !slices.Equal(numbers, []int{1, 2, 4}) {
		t.Errorf("%+v, %v, requests %v", res, err, numbers)
	}
	if got := m.TurnStates(); !slices.Equal(got, []string{"", "way-7", "way-7"}) || m.Prompts()[2].ToolChoice != nil {
		t.Errorf("tokens %q, tool_choice %s", got, choiceText(m.Prompts()[2].ToolChoice))
	}

	m = modeltest.New(t, modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "invalid_request_error", Message: "no"}))
	cfg, _ = newTurn(m)
	if res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？"); err == nil || res.Paused != nil {
		t.Errorf("%+v, %v; want an error, and no way on", res, err)
	}
}
