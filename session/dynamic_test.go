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

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

const mayBeDone = " It may have been done, in whole or in part: find out before you call it again."

func refundCall(id string) codexapi.Item {
	it := modeltest.Call(id, "refund", `{"amount":35}`)
	it.Namespace = "till"
	return it
}

// hostConfig is config(m) with a tool of the host's, till.refund.
func hostConfig(t *testing.T, m *modeltest.Model) Config {
	t.Helper()
	ts, err := tools.Dynamic([]dynamic.Tool{dynamic.Namespace("till", "The till",
		dynamic.Function("refund", "Pays money back", `{"type":"object","properties":{"amount":{"type":"number"}}}`))}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return askConfig(m, ts...)
}

// hostCall reads events up to the next DynamicToolCall.
func hostCall(t *testing.T, s *Session) (turnID string, _ DynamicToolCall) {
	t.Helper()
	for {
		ev := next(t, s)
		switch m := ev.Msg.(type) {
		case DynamicToolCall:
			return ev.ID, m
		case TurnComplete, TurnAborted:
			t.Fatalf("%s: the turn is over, and the host was not called", describe(ev))
		}
	}
}

func hostSays(turn, call, text string) DynamicToolResponse {
	return DynamicToolResponse{TurnID: turn, CallID: call, Result: dynamic.Result{Result: codexapi.Result{Text: text}}}
}

func respond(t *testing.T, s *Session, r DynamicToolResponse) {
	t.Helper()
	if err := s.RespondDynamicTool(t.Context(), r); err != nil {
		t.Fatalf("RespondDynamicTool(%s, %s): %v", r.TurnID, r.CallID, err)
	}
}

// TestDynamicTool: the call goes out as an event, and the turn waits; the
// host's word is the call's result, and the turn goes on to its end.
func TestDynamicTool(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("退了。"))
	s := Start(t.Context(), hostConfig(t, m))
	begin(t, s, "退 35 元")
	turn, c := hostCall(t, s)
	if turn != "1" || c.CallID != "call_1" || c.String() != "till.refund" || string(c.Arguments) != `{"amount":35}` || c.Within != 0 {
		t.Errorf("turn %s: %+v", turn, c)
	}
	if evs := queued(s); len(evs) != 0 || len(m.Prompts()) != 1 {
		t.Fatalf("while the host works: events %v, %d requests; want none, and 1", describeAll(evs), len(m.Prompts()))
	}
	respond(t, s, hostSays(turn, "call_1", "R-7001"))
	if got, want := upTo(t, s, turn), []string{"1 engine.ToolDone", "1 engine.RequestSent", "1 engine.ReplyReceived", "1 session.TurnComplete"}; !slices.Equal(got, want) {
		t.Errorf("after the result: %v\nwant %v", got, want)
	}
	if it := lastInput(m); it.CallID != "call_1" || it.Output != "R-7001" {
		t.Errorf("the model reads %+v", it)
	}
}

// TestDynamicToolRefused: results nothing waits for. The host hears of
// each, at once, and the call stays open for the right one, whose word
// stands though another comes after it.
func TestDynamicToolRefused(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("退了。").Hold(0, g))
	s := Start(t.Context(), hostConfig(t, m))
	refused := func(name string, r DynamicToolResponse, says string) {
		t.Helper()
		if err := s.RespondDynamicTool(t.Context(), r); !errors.Is(err, ErrNotWaiting) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v; want ErrNotWaiting, saying %q", name, err, says)
		}
	}
	refused("no turn is running", hostSays("1", "call_1", "x"), "turn 1 is over")
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	refused("another turn's", hostSays("99", "call_1", "x"), "turn 99 is over, turn "+turn+" is running")
	refused("another call's", hostSays(turn, "call_0", "x"), "call_0")
	respond(t, s, hostSays(turn, "call_1", "R-7001"))
	refused("said again", hostSays(turn, "call_1", "R-7002"), "call_1")
	g.Wait(t)
	refused("said again, the model at work", hostSays(turn, "call_1", "R-7003"), "call_1")
	g.Open()
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	if it := lastInput(m); it.Output != "R-7001" {
		t.Errorf("the model reads %q", it.Output)
	}
	shutdownNow(t, s)
	if err := s.RespondDynamicTool(t.Context(), hostSays(turn, "call_1", "x")); !errors.Is(err, ErrClosed) {
		t.Errorf("the session is over: %v, want ErrClosed", err)
	}
}

// TestDynamicToolTwoOpen: the host has both calls of a reply at once, and
// is done with the second first. Each gets its own result.
func TestDynamicToolTwoOpen(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(refundCall("call_1"), refundCall("call_2")), modeltest.Answer("都退了。"))
	s := Start(t.Context(), hostConfig(t, m))
	begin(t, s, "两单都退")
	turn, _ := hostCall(t, s)
	hostCall(t, s)
	for _, call := range []string{"call_2", "call_1"} {
		respond(t, s, hostSays(turn, call, "done "+call))
	}
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	input := m.Prompts()[1].Input
	for i, call := range []string{"call_1", "call_2"} {
		if it := input[len(input)-2+i]; it.CallID != call || it.Output != "done "+call {
			t.Errorf("result %d: %s %q, want %s's", i, it.CallID, it.Output, call)
		}
	}
}

// TestDynamicToolInterrupted: the user stops the turn while the host is at
// it. The turn does not wait for the host, not even the 100ms it gives a
// task; the history says that the refund may have been paid; and the
// host, done a moment later, hears that nobody will know.
func TestDynamicToolInterrupted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("先查一下。"))
		s := Start(t.Context(), hostConfig(t, m))
		begin(t, s, "退 35 元")
		turn, _ := hostCall(t, s)
		began := time.Now()
		submitOp(t, s, Interrupt{})
		aborted(t, s, turn)
		if took := time.Since(began); took != 0 {
			t.Errorf("the turn took %v to stop, waiting for the host", took)
		}
		want := "error: till.refund was called, and the turn was stopped before it gave a result." + mayBeDone
		if out, marker := lastItem(s, 2), lastItem(s, 1); out != want || !strings.HasPrefix(marker, "<turn_aborted>") {
			t.Errorf("the history ends with %q, %q\nwant %q, and the marker", out, marker, want)
		}
		time.Sleep(time.Second)
		if err := s.RespondDynamicTool(t.Context(), hostSays(turn, "call_1", "R-7001")); !errors.Is(err, ErrNotWaiting) {
			t.Errorf("a result a second later: %v, want ErrNotWaiting", err)
		}
		begin(t, s, "接着办")
		for { // the submissions in between have ids too
			if ev := next(t, s); ev.ID != turn {
				if done, ok := ev.Msg.(TurnComplete); ok {
					if done.Err != nil {
						t.Error(done.Err)
					}
					break
				}
			}
		}
		shutdownNow(t, s)
	})
}

// TestDynamicToolDoneThenInterrupted: the host's word is in, and the turn
// is stopped before the call has returned it. The history has it: the
// money is paid, and nobody will say so again.
func TestDynamicToolDoneThenInterrupted(t *testing.T) {
	for range 50 {
		g := modeltest.NewGate()
		m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
			if n == 1 {
				return modeltest.Calls(refundCall("call_1"))
			}
			return modeltest.Answer("退了。").Hold(0, g)
		})
		s := Start(t.Context(), hostConfig(t, m))
		begin(t, s, "退 35 元")
		turn, _ := hostCall(t, s)
		respond(t, s, hostSays(turn, "call_1", "R-7001"))
		submitOp(t, s, Interrupt{})
		aborted(t, s, turn)
		if out := lastItem(s, 2); out != "R-7001" {
			t.Fatalf("the call's result: %q, want R-7001", out)
		}
		shutdownNow(t, s)
	}
}

// TestDynamicToolNotSent: the turn is stopped before the call goes out.
// The host never hears of it, and the model reads that nothing was done.
func TestDynamicToolNotSent(t *testing.T) {
	var sent []Msg
	tc := &turnContext{waits: &waits{}, emit: func(m Msg) { sent = append(sent, m) }}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := tc.callHost(ctx, "call_1", dynamic.Call{Name: "refund"})
	if !errors.Is(err, dynamic.ErrNotSent) || !errors.Is(err, context.Canceled) || len(sent) != 0 {
		t.Errorf("%v, events %v; want ErrNotSent, context.Canceled, and none", err, sent)
	}
}

// TestDynamicToolTimeout: the host lost the call. The turn goes on when
// the time is up, not before; the host may say how it went after all, and
// hears that it is too late.
func TestDynamicToolTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := modeltest.NewGate()
		m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("没等到结果，先查一下。").Hold(0, g))
		cfg := hostConfig(t, m)
		cfg.DynamicToolTimeout = 2 * time.Minute
		s := Start(t.Context(), cfg)
		begin(t, s, "退 35 元")
		turn, c := hostCall(t, s)
		if c.Within != 2*time.Minute {
			t.Errorf("Within = %v, want 2m", c.Within)
		}
		time.Sleep(2*time.Minute - time.Second)
		synctest.Wait()
		if n := len(m.Prompts()); n != 1 {
			t.Fatalf("%d requests with a second left, want 1", n)
		}
		time.Sleep(time.Second)
		g.Wait(t)
		if err := s.RespondDynamicTool(t.Context(), hostSays(turn, "call_1", "R-7001")); !errors.Is(err, ErrNotWaiting) {
			t.Errorf("a result too late: %v, want ErrNotWaiting", err)
		}
		g.Open()
		if done := complete(t, s, turn); done.Err != nil {
			t.Fatal(done.Err)
		}
		if want := "error: till.refund was called, and gave no result within 2m0s." + mayBeDone; lastInput(m).Output != want {
			t.Errorf("the model reads %q\nwant %q", lastInput(m).Output, want)
		}
		shutdownNow(t, s)
	})
}

// TestDynamicToolWaitsForever: with no DynamicToolTimeout, a call open for
// a day is open still.
func TestDynamicToolWaitsForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("退了。"))
		s := Start(t.Context(), hostConfig(t, m))
		begin(t, s, "退 35 元")
		turn, _ := hostCall(t, s)
		time.Sleep(24 * time.Hour)
		respond(t, s, hostSays(turn, "call_1", "R-7001"))
		if done := complete(t, s, turn); done.Err != nil {
			t.Fatal(done.Err)
		}
		shutdownNow(t, s)
	})
}

// TestDynamicToolSteered: what the user says while the host is at it is
// no answer to the call, as it is to a question (Lesson 61): the call
// stays open, and the message goes with its result.
func TestDynamicToolSteered(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("退了，理由也写上了。"))
	s := Start(t.Context(), hostConfig(t, m))
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	if st, err := s.Steer(t.Context(), "理由写到货破损", turn); err != nil || !st.Steered {
		t.Fatalf("Steer = %+v, %v", st, err)
	}
	respond(t, s, hostSays(turn, "call_1", "R-7001"))
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	input := m.Prompts()[1].Input
	if got, want := describeItems(input[len(input)-2:]), []string{"function_call_output call_1 R-7001", "message user 理由写到货破损"}; !slices.Equal(got, want) {
		t.Errorf("the next request ends with %q, want %q", got, want)
	}
}

// TestDynamicToolSuspended: the process is told to exit while the host is
// at it. The file says the refund may have been paid, and the turn, going
// on in another process, tells the model so.
func TestDynamicToolSuspended(t *testing.T) {
	cfg := hostConfig(t, modeltest.New(t, modeltest.Calls(refundCall("call_1"))))
	cfg.Rollout, _ = lockedRollout(t)
	s := Start(t.Context(), cfg)
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != turn {
		t.Fatalf("Suspend = %+v, %v", out, err)
	}
	m := modeltest.New(t, modeltest.Answer("先查一下。"))
	again, _ := resume(t, cfg.Rollout.Path(), hostConfig(t, m))
	if _, err := again.RecoverTurn(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	if done := complete(t, again, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	if out := lastInput(m).Output; !strings.HasSuffix(out, mayBeDone) {
		t.Errorf("the model reads %q", out)
	}
	shutdownNow(t, again)
}

// TestDynamicToolFailed: a tool that failed says why, and the client can
// tell it failed.
func TestDynamicToolFailed(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(refundCall("call_1")), modeltest.Answer("没有这张单。"))
	s := Start(t.Context(), hostConfig(t, m))
	begin(t, s, "退 35 元")
	turn, _ := hostCall(t, s)
	r := hostSays(turn, "call_1", "no such order")
	r.Failed = true
	respond(t, s, r)
	if done := complete(t, s, turn); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got := lastInput(m).Result(); !reflect.DeepEqual(got, codexapi.Result{Text: "error: no such order"}) {
		t.Errorf("the model reads %+v", got)
	}
}
