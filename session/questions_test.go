package session

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// asyncCall is a call of the model's that asks each of titles, and does
// not wait.
func asyncCall(id string, titles ...string) codexapi.Item {
	var qs []string
	for _, title := range titles {
		qs = append(qs, `{"title":"`+title+`","options":["留着","删"]}`)
	}
	return modeltest.Call(id, "request_user_input_async", `{"questions":[`+strings.Join(qs, ",")+`]}`)
}

// posted reads events up to the next QuestionsPosted.
func posted(t *testing.T, s *Session) []ask.Posted {
	t.Helper()
	for {
		ev := next(t, s)
		if te, ok := ev.Msg.(TurnEvent); ok {
			if q, ok := te.Event.(engine.QuestionsPosted); ok {
				return q.Questions
			}
		}
		if _, ok := ev.Msg.(TurnComplete); ok {
			t.Fatal("the turn is over, and nothing was asked")
		}
	}
}

// heard is what the model reads last, if it is a message of the user's.
func heard(m *modeltest.Model) string {
	it := lastInput(m)
	if it.Type != "message" || it.Role != "user" {
		return "(" + it.Type + " " + it.Role + ")"
	}
	return it.Content[0].Text
}

// TestAskAsync: the model asks, and goes on: its next request goes out with
// the question open. The answer comes while the model is at work, and the
// next request carries it, after all the turn did meanwhile.
func TestAskAsync(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t,
		modeltest.Calls(asyncCall("call_1", "1 号删吗？")),
		modeltest.Calls(modeltest.Call("call_2", "lookup", `{}`)).Hold(0, g),
		modeltest.Answer("导出写好了，1 号删了。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInputAsync(), tools.New(codexapi.Tool{Type: "function", Name: "lookup"}, func(context.Context, struct{}) (string, error) { return "found", nil })))
	begin(t, s, "把过期的笔记删掉，再加一个导出")
	qs := posted(t, s)
	if want := []ask.Posted{{ID: `["request_user_input_async","call_1",0]`, Title: "1 号删吗？", Options: []string{"留着", "删"}}}; !reflect.DeepEqual(qs, want) {
		t.Fatalf("posted %+v\nwant %+v", qs, want)
	}
	g.Wait(t) // nobody has answered, and the model is asked again
	if it := lastInput(m); it.CallID != "call_1" || it.Output != `{"accepted":true}` {
		t.Errorf("the model reads %+v", it)
	}
	answer := ask.Message(qs[0].Reply("删"))
	if st, err := s.Steer(t.Context(), answer, "1"); err != nil || !st.Steered {
		t.Fatalf("Steer: %+v, %v", st, err)
	}
	g.Open()
	if done := complete(t, s, "1"); done.Err != nil || done.Result.LastMessage != "导出写好了，1 号删了。" {
		t.Fatalf("%+v", done)
	}
	if got := heard(m); got != answer {
		t.Errorf("the model reads last %q, want the answer", got)
	}
	if it := m.Prompts()[2].Input; it[len(it)-2].CallID != "call_2" {
		t.Errorf("before the answer: %+v, want the result of call_2", it[len(it)-2])
	}
}

// TestAskAsyncLate: the turn is over when the answer comes. It starts a
// turn of its own, and the model has the question above it.
func TestAskAsyncLate(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(asyncCall("call_1", "1 号删吗？")), modeltest.Answer("没删，等你定。"), modeltest.Answer("删了。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInputAsync()))
	begin(t, s, "把过期的笔记删掉")
	qs := posted(t, s)
	complete(t, s, "1")
	st, err := s.StartOrSteer(t.Context(), ask.Message(qs[0].Reply("删")))
	if err != nil || st.Steered || st.TurnID == "" {
		t.Fatalf("StartOrSteer: %+v, %v; want a new turn", st, err)
	}
	if done := complete(t, s, st.TurnID); done.Err != nil || done.Result.LastMessage != "删了。" {
		t.Fatalf("%+v", done)
	}
}

// TestAskAsyncAtTheEnd: the answer comes as the turn ends, now before its
// last look, now after. Whichever it is, the history has it once, and the
// model reads it.
func TestAskAsyncAtTheEnd(t *testing.T) {
	steered := 0
	for i := range 200 {
		g := modeltest.NewGate()
		m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
			switch n {
			case 1:
				return modeltest.Calls(asyncCall("call_1", "1 号删吗？"))
			case 2:
				return modeltest.Answer("没删，等你定。").Hold(0, g)
			}
			return modeltest.Answer("删了。")
		})
		s := Start(t.Context(), askConfig(m, tools.RequestUserInputAsync()))
		begin(t, s, "把过期的笔记删掉")
		answer := ask.Message(posted(t, s)[0].Reply("删"))
		g.Wait(t)
		g.Open()
		for range i % 8 { // a little later each time
			time.Sleep(time.Microsecond)
		}
		st, err := s.StartOrSteer(t.Context(), answer)
		if err != nil || st.NotStarted != "" {
			t.Fatalf("StartOrSteer: %+v, %v", st, err)
		}
		if st.Steered {
			steered++
		}
		if done := complete(t, s, st.TurnID); done.Err != nil || done.Result.LastMessage != "删了。" {
			t.Fatalf("steered %v: %+v; want the model to have read the answer", st.Steered, done)
		}
		n := 0
		for _, it := range s.history.ForPrompt() {
			if it.Role == "user" && it.Content[0].Text == answer {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("steered %v: the history has the answer %d times", st.Steered, n)
		}
		shutdownNow(t, s)
	}
	t.Logf("%d of 200 answers were steered in, the rest started a turn", steered)
}

// TestAsyncAnswerLeavesTheOtherQuestion: one question the turn waits for,
// one it does not, from before the model was switched, say. The answer to
// the second is no answer to the first, which stays open; anything else
// the user says closes it (Lesson 61).
func TestAsyncAnswerLeavesTheOtherQuestion(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("好的。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
	begin(t, s, "把过期的笔记删掉")
	turn, q := question(t, s)
	answer := ask.Message(ask.Posted{ID: "x", Title: "以后留几天？"}.Reply("30 天"))
	if st, err := s.Steer(t.Context(), answer, turn); err != nil || !st.Steered {
		t.Fatalf("Steer: %+v, %v", st, err)
	}
	id := submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: q.CallID, Answers: ask.Answers{"which": {"只删 1"}}})
	var refused error
	for done := false; !done; {
		ev := next(t, s)
		switch msg := ev.Msg.(type) {
		case Error:
			if ev.ID == id {
				refused = msg.Err
			}
		case TurnComplete:
			done = true
		}
	}
	if errors.Is(refused, ErrNotWaiting) {
		t.Error("the answer to one question closed the other")
	}
	in := m.Prompts()[1].Input
	if out := in[len(in)-2].Output; out != `{"answers":{"which":{"answers":["只删 1"]}}}` || heard(m) != answer {
		t.Errorf("the model reads %q, then %q", out, heard(m))
	}
}

// TestOneQuestionTool: a model has one way to ask, by its catalog entry,
// in the entry's words if it has any. A message the entry got wrong costs
// a warning, not the tool.
func TestOneQuestionTool(t *testing.T) {
	text := func(s string) *string { return &s }
	cfg := askConfig(modeltest.New(t), tools.RequestUserInput(), tools.UpdatePlan(), tools.RequestUserInputAsync())
	cfg.Lookup = func(string) models.Info { return models.Info{} }
	own := tools.RequestUserInputAsync().Spec()
	for _, tt := range []struct {
		name        string
		m           models.Info
		want        []string
		description string
		err         string
	}{
		{"not listed", models.Info{}, []string{"request_user_input", "update_plan"}, "", ""},
		{"listed", models.Info{ExperimentalSupportedTools: []string{"request_user_input_async"}}, []string{"update_plan", "request_user_input_async"}, own.Description, ""},
		{"by its old name, in the entry's words", models.Info{ExperimentalSupportedTools: []string{"clock", "send_user_message_async"},
			ModelMessages: models.ModelMessages{Tools: models.ToolMessages{SendUserMessageAsync: &models.ToolMessage{Description: text("Ask.")},
				Prefixes: map[string]string{"request_user_input_async": "Be brief."}}}},
			[]string{"update_plan", "request_user_input_async"}, "Be brief.\n\nAsk.", ""},
		{"bad words", models.Info{ExperimentalSupportedTools: []string{"send_user_message_async"},
			ModelMessages: models.ModelMessages{Tools: models.ToolMessages{SendUserMessageAsync: &models.ToolMessage{Parameters: text("{")}}}},
			[]string{"update_plan", "request_user_input_async"}, own.Description, "the parameters for request_user_input_async: unexpected end of JSON input"},
	} {
		for range 2 { // what one request is sent does not change the next's
			got, err := cfg.ToolsFor(tt.m)
			var names []string
			for _, s := range got {
				names = append(names, s.Name)
			}
			if !slices.Equal(names, tt.want) {
				t.Errorf("%s: %v, want %v", tt.name, names, tt.want)
			} else if last := got[len(got)-1]; tt.description != "" && last.Description != tt.description {
				t.Errorf("%s: described %q, want %q", tt.name, last.Description, tt.description)
			}
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || err.Error() != tt.err) {
				t.Errorf("%s: %v, want %q", tt.name, err, tt.err)
			}
		}
	}
	cfg = askConfig(modeltest.New(t), tools.RequestUserInput())
	cfg.Lookup = func(string) models.Info { return models.Info{} }
	if got, _ := cfg.ToolsFor(models.Info{ExperimentalSupportedTools: []string{"send_user_message_async"}}); len(got) != 1 || got[0].Name != "request_user_input" {
		t.Errorf("the host has only the one that waits: %+v", got)
	}
}

// TestOpenQuestions: what the history leaves open.
func TestOpenQuestions(t *testing.T) {
	asked := func(id string, titles ...string) []codexapi.Item {
		call := asyncCall(id, titles...)
		return []codexapi.Item{call, codexapi.ToolOutput(call, `{"accepted":true}`)}
	}
	id := func(call string, n int) string { return ask.Post(call, make([]ask.AsyncQuestion, n+1))[n].ID }
	answer := func(ids ...string) codexapi.Item {
		var rs []ask.Reply
		for _, id := range ids {
			rs = append(rs, ask.Reply{ID: id, Question: "？", Answer: "删"})
		}
		return codexapi.UserMessage(ask.Message(rs...))
	}
	refused := asyncCall("r", "")
	for _, tt := range []struct {
		name  string
		items []codexapi.Item
		want  []string // titles
	}{
		{"nothing asked", []codexapi.Item{codexapi.UserMessage("你好")}, nil},
		{"asked", slices.Concat([]codexapi.Item{codexapi.UserMessage("删掉")}, asked("a", "一", "二"), asked("b", "三")), []string{"一", "二", "三"}},
		{"one answered", slices.Concat(asked("a", "一", "二"), []codexapi.Item{answer(id("a", 1))}), []string{"一"}},
		{"all answered", slices.Concat(asked("a", "一", "二"), []codexapi.Item{answer(id("a", 1), id("a", 0))}), nil},
		{"another call's answered", slices.Concat(asked("a", "一"), []codexapi.Item{answer(id("b", 0))}), []string{"一"}},
		{"something else said", slices.Concat(asked("a", "一"), []codexapi.Item{codexapi.UserMessage("先不管它")}, asked("b", "二")), []string{"二"}},
		{"stopped, and a command run", slices.Concat(asked("a", "一"), []codexapi.Item{codexapi.UserMessage(turnAbortedMarker), codexapi.UserMessage(userShellRecord("ls", 0, 0, ""))}), []string{"一"}},
		{"the model said something", slices.Concat(asked("a", "一"), []codexapi.Item{modeltest.Message("final_answer", "等你定。")}), []string{"一"}},
		{"refused", []codexapi.Item{refused, codexapi.ToolOutput(refused, "error: question titles must not be empty")}, nil},
		{"no result: the process died", []codexapi.Item{asyncCall("a", "一")}, nil},
	} {
		var got []string
		for _, q := range (&Restored{items: tt.items}).Questions() {
			got = append(got, q.Title)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: open %v, want %v", tt.name, got, tt.want)
		}
	}
}
