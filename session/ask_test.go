package session

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

const whichNotes = `{"questions":[{"id":"which","header":"范围","question":"删哪几条？","options":[` +
	`{"label":"1 和 3（推荐）","description":"都过了日子"},{"label":"只删 1","description":"季度总结还留着"}]}]}`

func askCall(id string) codexapi.Item {
	return modeltest.Call(id, "request_user_input", whichNotes)
}

// askConfig is config(m) with ts as its tools.
func askConfig(m *modeltest.Model, ts ...tools.Tool) Config {
	cfg := config(m)
	r := tools.MustRegistry(ts...)
	cfg.Engine.Tools, cfg.Engine.RunTool, cfg.Engine.RunCall = r.Specs(), nil, r.RunCall
	cfg.Engine.Parallel, cfg.Engine.FinishesOnCancel = r.Parallel, r.FinishesOnCancel
	return cfg
}

// begin starts a turn, and does not wait for it.
func begin(t *testing.T, s *Session, text string) {
	t.Helper()
	if r, err := s.StartTurn(t.Context(), text); err != nil || r.TurnID == "" {
		t.Fatalf("StartTurn(%q): %+v, %v", text, r, err)
	}
}

// question reads events up to the next UserInputRequested.
func question(t *testing.T, s *Session) (turnID string, _ UserInputRequested) {
	t.Helper()
	for {
		ev := next(t, s)
		switch m := ev.Msg.(type) {
		case UserInputRequested:
			return ev.ID, m
		case TurnComplete, TurnAborted:
			t.Fatalf("%s: the turn is over, and nothing was asked", describe(ev))
		}
	}
}

// refusal reads events up to the Error that answers submission id.
func refusal(t *testing.T, s *Session, id string) error {
	t.Helper()
	for {
		if ev := next(t, s); ev.ID == id {
			return ev.Msg.(Error).Err
		}
	}
}

// refusalAndEnd reads events up to both the Error that answers submission
// id and the end of turn. The turn goes on while the refusal is on its way,
// so either may come first: to look for one, then for the other, could
// throw away the one that came early, and wait for it for good.
func refusalAndEnd(t *testing.T, s *Session, id, turn string) (done TurnComplete, refused error) {
	t.Helper()
	for over := false; !over || refused == nil; {
		ev := next(t, s)
		switch m := ev.Msg.(type) {
		case Error:
			if ev.ID == id {
				refused = m.Err
			}
		case TurnComplete:
			if ev.ID == turn {
				done, over = m, true
			}
		}
	}
	return done, refused
}

func submitOp(t *testing.T, s *Session, op Op) string {
	t.Helper()
	id, err := s.Submit(t.Context(), op)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// lastItem is the item back from the end of the history, 1 the last: its
// text, or a call's result. The turn is over.
func lastItem(s *Session, back int) string {
	items := s.history.ForPrompt()
	it := items[len(items)-back]
	if it.IsToolOutput() {
		return it.Output
	}
	return it.Content[0].Text
}

// lastInput is the last item of the model's last request.
func lastInput(m *modeltest.Model) codexapi.Item {
	ps := m.Prompts()
	input := ps[len(ps)-1].Input
	return input[len(input)-1]
}

// TestAsk: the model asks in the middle of a turn. The turn waits, still
// the same turn; the answer comes back as the call's result, and the turn
// goes on to its end.
func TestAsk(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("删了 1。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
	begin(t, s, "把过期的笔记删掉")
	turn, q := question(t, s)
	want := UserInputRequested{CallID: "call_1", Questions: []ask.Question{{ID: "which", Header: "范围", Question: "删哪几条？",
		Options: []ask.Option{{Label: "1 和 3（推荐）", Description: "都过了日子"}, {Label: "只删 1", Description: "季度总结还留着"}}}}}
	if turn != "1" || !reflect.DeepEqual(q, want) {
		t.Fatalf("turn %s asks %+v\nwant turn 1, %+v", turn, q, want)
	}
	if evs := queued(s); len(evs) != 0 || len(m.Prompts()) != 1 {
		t.Fatalf("while the question is open: events %v, %d requests; want none, and 1", describeAll(evs), len(m.Prompts()))
	}
	submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: q.CallID, Answers: ask.Answers{"which": {"只删 1"}}})
	if got, want := upTo(t, s, turn), []string{"1 engine.ToolDone", "1 engine.RequestSent", "1 engine.ReplyReceived", "1 session.TurnComplete"}; !slices.Equal(got, want) {
		t.Errorf("after the answer: %v\nwant %v", got, want)
	}
	if it := lastInput(m); it.CallID != "call_1" || it.Output != `{"answers":{"which":{"answers":["只删 1"]}}}` {
		t.Errorf("the model reads %+v", it)
	}
}

// TestAskRefused: answers nobody waits for. Each is told so, with the id
// of its submission, and the question stays open for the right one.
func TestAskRefused(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("好的。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
	both := ask.Answers{"which": {"1 和 3（推荐）"}}
	next(t, s) // SessionConfigured
	id := submitOp(t, s, UserInputAnswer{TurnID: "1", CallID: "call_1", Answers: both})
	if err := refusal(t, s, id); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("no turn is running: %v, want ErrNotWaiting", err)
	}
	begin(t, s, "把过期的笔记删掉")
	turn, _ := question(t, s)
	for _, c := range []struct {
		name string
		op   UserInputAnswer
		want error
		says string
	}{
		{"another turn's", UserInputAnswer{TurnID: "99", CallID: "call_1", Answers: both}, ErrNotWaiting, "turn 99 is over, turn " + turn + " is running"},
		{"another call's", UserInputAnswer{TurnID: turn, CallID: "call_0", Answers: both}, ErrNotWaiting, "call_0"},
		{"another question's", UserInputAnswer{TurnID: turn, CallID: "call_1", Answers: ask.Answers{"what": {"x"}}}, ask.ErrUnknownQuestion, `"what"`},
	} {
		if err := refusal(t, s, submitOp(t, s, c.op)); !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v; want %v, saying %q", c.name, err, c.want, c.says)
		}
	}
	right := UserInputAnswer{TurnID: turn, CallID: "call_1", Answers: both}
	submitOp(t, s, right)
	done, err := refusalAndEnd(t, s, submitOp(t, s, right), turn)
	if !errors.Is(err, ErrNotWaiting) {
		t.Errorf("answered again: %v, want ErrNotWaiting", err)
	}
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	if it := lastInput(m); it.Output != both.String() {
		t.Errorf("the model reads %q", it.Output)
	}
}

// TestAskTwoOpen: two questions are open at once, which a tool that lets
// its calls run side by side makes possible, and the second is answered
// first. Each call gets its own answer.
func TestAskTwoOpen(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1"), askCall("call_2")), modeltest.Answer("好的。"))
	s := Start(t.Context(), askConfig(m, tools.Parallel(tools.RequestUserInput())))
	begin(t, s, "两件事都问我")
	turn, _ := question(t, s)
	question(t, s)
	for _, call := range []string{"call_2", "call_1"} {
		submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: call, Answers: ask.Answers{"which": {"答 " + call}}})
	}
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	input := m.Prompts()[1].Input
	for i, call := range []string{"call_1", "call_2"} { // the results in the order of the calls (Lesson 13)
		if it := input[len(input)-2+i]; it.CallID != call || !strings.Contains(it.Output, "答 "+call) {
			t.Errorf("result %d: %s %q, want the answer to %s", i, it.CallID, it.Output, call)
		}
	}
}

// TestAskHoldsWhatFollows: the model asks, and in the same reply calls a
// tool that deletes. The tool does not run while the question is open.
func TestAskHoldsWhatFollows(t *testing.T) {
	ran := make(chan struct{}, 1)
	del := tools.Parallel(tools.New(codexapi.Tool{Type: "function", Name: "delete"}, func(context.Context, struct{}) (string, error) {
		ran <- struct{}{}
		return "deleted", nil
	}))
	m := modeltest.New(t, modeltest.Calls(askCall("call_1"), modeltest.Call("call_2", "delete", "{}")))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput(), del))
	begin(t, s, "把过期的笔记删掉")
	turn, _ := question(t, s) // the reply is in by now, both calls known (engine.AfterComplete)
	submitOp(t, s, Interrupt{})
	aborted(t, s, turn)
	if len(ran) != 0 {
		t.Error("the tool ran before the user had answered")
	}
	if got := lastItem(s, 2); got != abortedBeforeDispatch {
		t.Errorf("the second call's result: %q, want %q", got, abortedBeforeDispatch)
	}
}

const abortedBeforeDispatch = "aborted before dispatch" // engine's

// TestAskInterrupted: the user stops the turn instead of answering. The
// call has its result, which says there was no answer; an answer that
// comes now is told it is too late; the next turn's request is one the API
// takes (modeltest checks the pairs).
func TestAskInterrupted(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("好，不删。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
	begin(t, s, "把过期的笔记删掉")
	turn, q := question(t, s)
	submitOp(t, s, Interrupt{})
	aborted(t, s, turn)
	if out, marker := lastItem(s, 2), lastItem(s, 1); out != "No answer came: the turn was stopped while the question was open." || !strings.HasPrefix(marker, "<turn_aborted>") {
		t.Errorf("the history ends with %q, %q", out, marker)
	}
	late := submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: q.CallID, Answers: ask.Answers{"which": {"只删 1"}}})
	if err := refusal(t, s, late); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("a late answer: %v, want ErrNotWaiting", err)
	}
	begin(t, s, "那先别删")
	if done := complete(t, s, "4"); done.Err != nil {
		t.Error(done.Err)
	}
}

// TestAskAnsweredThenInterrupted: the answer is in, and the turn is
// stopped before the call has returned it. The history has the answer: the
// user gave it, and will not give it again.
func TestAskAnsweredThenInterrupted(t *testing.T) {
	for range 50 {
		g := modeltest.NewGate() // stays shut: if a second request goes out, it is stopped
		m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
			if n == 1 {
				return modeltest.Calls(askCall("call_1"))
			}
			return modeltest.Answer("删了 1。").Hold(0, g)
		})
		s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
		begin(t, s, "把过期的笔记删掉")
		turn, q := question(t, s)
		submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: q.CallID, Answers: ask.Answers{"which": {"只删 1"}}})
		submitOp(t, s, Interrupt{})
		aborted(t, s, turn)
		if out := lastItem(s, 2); out != `{"answers":{"which":{"answers":["只删 1"]}}}` {
			t.Fatalf("the call's result: %q, want the answer", out)
		}
		shutdownNow(t, s)
	}
}

func shutdownNow(t *testing.T, s *Session) {
	t.Helper()
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestAskTimeout: nobody answers. The turn goes on when the time is up,
// not before, and the model reads that nobody did. The event said how long
// there was.
func TestAskTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("没删，等你定。"))
		cfg := askConfig(m, tools.RequestUserInput())
		cfg.AskTimeout = 2 * time.Minute
		s := Start(t.Context(), cfg)
		begin(t, s, "把过期的笔记删掉")
		turn, q := question(t, s)
		if q.Within != 2*time.Minute {
			t.Errorf("Within = %v, want 2m", q.Within)
		}
		time.Sleep(2*time.Minute - time.Second)
		synctest.Wait()
		if n := len(m.Prompts()); n != 1 {
			t.Fatalf("%d requests with a second left, want 1", n)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if done := complete(t, s, turn); done.Err != nil {
			t.Fatal(done.Err)
		}
		if it := lastInput(m); !strings.HasPrefix(it.Output, "The user did not answer within 2m0s;") {
			t.Errorf("the model reads %q", it.Output)
		}
		shutdownNow(t, s)
	})
}

// TestAskWaitsForever: with no AskTimeout, a question open for a day is
// open still.
func TestAskWaitsForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("好的。"))
		s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
		begin(t, s, "把过期的笔记删掉")
		turn, q := question(t, s)
		time.Sleep(24 * time.Hour)
		submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: q.CallID})
		if done := complete(t, s, turn); done.Err != nil {
			t.Fatal(done.Err)
		}
		if it := lastInput(m); !strings.HasPrefix(it.Output, "The question was closed without an answer.") {
			t.Errorf("the model reads %q", it.Output)
		}
		shutdownNow(t, s)
	})
}

// TestAskSteered: the user sends a message while the question is open. It
// is taken for what they have to say: the question closes, and the next
// request carries the call's result, then the message.
func TestAskSteered(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("好，只列出来。"))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
	begin(t, s, "把过期的笔记删掉")
	turn, q := question(t, s)
	if st, err := s.Steer(t.Context(), "先别删，列出来我看看", turn); err != nil || !st.Steered {
		t.Fatalf("Steer = %+v, %v", st, err)
	}
	late := submitOp(t, s, UserInputAnswer{TurnID: turn, CallID: q.CallID, Answers: ask.Answers{"which": {"只删 1"}}})
	done, err := refusalAndEnd(t, s, late, turn)
	if !errors.Is(err, ErrNotWaiting) {
		t.Errorf("an answer after the message: %v, want ErrNotWaiting", err)
	}
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	input := m.Prompts()[1].Input
	got := describeItems(input[len(input)-2:])
	want := []string{"function_call_output call_1 The user did not answer the question, but sent a message instead, which comes next. Go by what it says.",
		"message user 先别删，列出来我看看"}
	if !slices.Equal(got, want) {
		t.Errorf("the next request ends with\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestAskShutdown: the session ends with a question open: the turn ends as
// one interrupted, and nothing waits any more.
func TestAskShutdown(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1")))
	s := Start(t.Context(), askConfig(m, tools.RequestUserInput()))
	begin(t, s, "把过期的笔记删掉")
	turn, _ := question(t, s)
	submitOp(t, s, Shutdown{})
	aborted(t, s, turn)
	if ev := next(t, s); !isShutdown(ev) {
		t.Errorf("after TurnAborted: %s, want ShutdownComplete", describe(ev))
	}
	if _, err := s.Submit(t.Context(), UserInputAnswer{TurnID: turn, CallID: "call_1"}); err != nil && !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
}

// TestAskSuspended: the process is told to exit with a question open. The
// file says no answer came; the turn, going on in another process, sends
// that to the model, which can ask again, and this time gets its answer.
func TestAskSuspended(t *testing.T) {
	cfg := askConfig(modeltest.New(t, modeltest.Calls(askCall("call_1"))), tools.RequestUserInput())
	cfg.Rollout, _ = lockedRollout(t)
	s := Start(t.Context(), cfg)
	begin(t, s, "把过期的笔记删掉")
	turn, _ := question(t, s)
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != turn {
		t.Fatalf("Suspend = %+v, %v", out, err)
	}
	m := modeltest.New(t, modeltest.Calls(askCall("call_2")), modeltest.Answer("删了 1。"))
	again, _ := resume(t, cfg.Rollout.Path(), askConfig(m, tools.RequestUserInput()))
	if _, err := again.RecoverTurn(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	id, q := question(t, again)
	if id != turn || q.CallID != "call_2" {
		t.Errorf("turn %s asks as %s, want turn %s, call_2", id, q.CallID, turn)
	}
	input := m.Prompts()[0].Input
	if got := describeItems(input[len(input)-1:])[0]; got != "function_call_output call_1 No answer came: the turn was stopped while the question was open." {
		t.Errorf("the request that goes on ends with %q", got)
	}
	submitOp(t, again, UserInputAnswer{TurnID: turn, CallID: "call_2", Answers: ask.Answers{"which": {"只删 1"}}})
	if done := complete(t, again, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	shutdownNow(t, again)
}
