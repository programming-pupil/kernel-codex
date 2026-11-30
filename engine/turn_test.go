package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// boxes is the tool of these tests: open_box opens a box and says what is
// inside. Box A points to box C, so the model cannot know where to look
// next before it has the first result.
var boxes = map[string]string{
	"A": "一张纸条：数字在 C 盒子里。",
	"B": "空的。",
	"C": "7319",
}

var openBox = codexapi.FunctionTool("open_box", "打开一个盒子，返回里面的东西。",
	json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"盒子的名字，一个大写字母，比如 A"}},`+
		`"required":["name"],"additionalProperties":false}`))

// newTurn returns a config with the model m and open_box, and the list
// the call_ids of the calls it runs go into.
func newTurn(m model.Model) (engine.Config, *[]string) {
	var ran []string
	return engine.Config{
		Model:     m,
		ModelName: "fake",
		Tools:     []codexapi.Tool{openBox},
		RunTool: func(_ context.Context, call codexapi.Item) string {
			ran = append(ran, call.CallID)
			if call.Name != "open_box" {
				return "error: unknown tool " + call.Name
			}
			var args struct{ Name string }
			if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
				return "error: " + err.Error()
			}
			if in, ok := boxes[args.Name]; ok {
				return in
			}
			return "error: no box " + args.Name
		},
	}, &ran
}

func open(callID, name string) codexapi.Item {
	return modeltest.Call(callID, "open_box", fmt.Sprintf(`{"name":%q}`, name))
}

// newHistory returns a history that holds the program's instructions, as
// a conversation does before its first turn.
func newHistory() *history.History {
	var h history.History
	h.Record(codexapi.DeveloperMessage("需要时调用 open_box。"))
	return &h
}

func types(items []codexapi.Item) string {
	var s []string
	for _, it := range items {
		s = append(s, it.Type)
	}
	return strings.Join(s, " ")
}

// TestRunTurnAnswersRightAway: no tool call, so one request, and the turn
// is over.
func TestRunTurnAnswersRightAway(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("你好。"))
	cfg, ran := newTurn(m)
	h := newHistory()

	res, err := engine.RunTurn(context.Background(), cfg, h, "你好")
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 1 || res.LastMessage != "你好。" || len(*ran) != 0 {
		t.Fatalf("result %+v, ran %v", res, *ran)
	}
	if got := types(h.ForPrompt()); got != "message message message" {
		t.Errorf("history: %s", got)
	}
}

// TestRunTurnGoesRound follows a chain: box A says the number is in box
// C, so the model needs two rounds of tools, one after the other, and a
// third request to answer. Each request is the one before it, plus the
// reply to it, plus one result per call.
func TestRunTurnGoesRound(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(open("call_1", "A")),
		modeltest.Calls(open("call_2", "C")),
		modeltest.Answer("数字是 7319。"),
	)
	cfg, ran := newTurn(m)
	h := newHistory()

	res, err := engine.RunTurn(context.Background(), cfg, h, "先打开 A 盒子，照着提示找到那个数字。")
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 3 || res.LastMessage != "数字是 7319。" {
		t.Fatalf("result %+v", res)
	}
	if !slices.Equal(*ran, []string{"call_1", "call_2"}) {
		t.Errorf("ran %v", *ran)
	}
	prompts := m.Prompts()
	want := []string{
		"message message",
		"message message function_call function_call_output",
		"message message function_call function_call_output function_call function_call_output",
	}
	for i, p := range prompts {
		if got := types(p.Input); got != want[i] {
			t.Errorf("request %d: %s\nwant: %s", i+1, got, want[i])
		}
		if i > 0 && !slices.EqualFunc(prompts[i-1].Input, p.Input[:len(prompts[i-1].Input)], sameItem) {
			t.Errorf("request %d does not start with request %d", i+1, i)
		}
	}
	if out := prompts[2].Input[3]; out.CallID != "call_1" || out.Output != boxes["A"] {
		t.Errorf("result of call_1: %+v", out)
	}
	if got := types(h.ForPrompt()); got != want[2]+" message" {
		t.Errorf("history: %s", got)
	}
}

// TestRunTurnResultsInCallOrder: a reply with three calls gets three
// results, right after its items, in the order of the calls.
func TestRunTurnResultsInCallOrder(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "三个都打开。"),
			open("call_a", "A"), open("call_b", "B"), open("call_x", "X")),
		modeltest.Answer("A 里有纸条，B 是空的，没有 X。"),
	)
	cfg, _ := newTurn(m)
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "打开 A、B、X。"); err != nil {
		t.Fatal(err)
	}
	input := m.Prompts()[1].Input
	var got []string
	for _, it := range input[2:] {
		got = append(got, it.Type+" "+it.CallID)
	}
	want := []string{"message ", "function_call call_a", "function_call call_b", "function_call call_x",
		"function_call_output call_a", "function_call_output call_b", "function_call_output call_x"}
	if !slices.Equal(got, want) {
		t.Fatalf("request 2 after the user's message:\n got %q\nwant %q", got, want)
	}
	if out := input[8].Output; out != "error: no box X" {
		t.Errorf("the result of a call that failed is %q, want the error", out)
	}
}

func sameItem(a, b codexapi.Item) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// notDone is reply with end_turn false: the model is not done, though it
// called no tool.
func notDone(reply modeltest.Reply) modeltest.Reply {
	last := len(reply.Events) - 1
	c := reply.Events[last].(codexapi.Completed)
	endTurn := false
	c.EndTurn = &endTurn
	reply.Events[last] = c
	return reply
}

// TestRunTurnEndTurnFalse: no call, but end_turn false, so the turn sends
// the history again, with nothing new from the user, and the model goes on
// where it left off. Codex tests the same case
// (partial_answers_preserve_phase_across_sampling_continuation).
func TestRunTurnEndTurnFalse(t *testing.T) {
	m := modeltest.New(t,
		notDone(modeltest.Items(modeltest.Message("partial_answer", "A 里是一张纸条。"))),
		modeltest.Answer("纸条说数字在 C 盒子里。"),
	)
	cfg, _ := newTurn(m)
	res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？")
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 2 || res.LastMessage != "纸条说数字在 C 盒子里。" {
		t.Fatalf("result %+v", res)
	}
	input := m.Prompts()[1].Input
	if last := input[len(input)-1]; last.Role != "assistant" || last.Phase != "partial_answer" {
		t.Errorf("request 2 ends with %+v, want the partial answer", last)
	}
}

// TestRunTurnStopsAtError: the second request fails, so the turn is over,
// with the error as it came. The history keeps the first round, call and
// result together, and the next turn can send it as it is.
func TestRunTurnStopsAtError(t *testing.T) {
	limited := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Rate limit reached."}
	cut := modeltest.Reply{Events: []codexapi.Event{ // no Completed
		codexapi.Created{ResponseID: "resp_cut"},
		codexapi.OutputItemDone{Item: open("call_cut", "C")},
	}}
	for _, tt := range []struct {
		name  string
		reply modeltest.Reply
		want  error
	}{
		{"refused", modeltest.Fail(limited), limited},
		{"stream cut short", cut, model.ErrStreamClosed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(open("call_1", "A")), tt.reply, modeltest.Answer("接着说。"))
			cfg, _ := newTurn(m)
			h := newHistory()

			res, err := engine.RunTurn(context.Background(), cfg, h, "先打开 A 盒子。")
			if !errors.Is(err, tt.want) || res.Requests != 2 {
				t.Fatalf("err %v, result %+v", err, res)
			}
			want := "message message function_call function_call_output"
			if got := types(h.ForPrompt()); got != want {
				t.Fatalf("history after the error: %s\nwant: %s", got, want)
			}
			// The user carries on. The fake refuses a history whose calls
			// and results do not pair up, as the API does.
			if _, err := engine.RunTurn(context.Background(), cfg, h, "接着找。"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestRunTurnHasNoCap: a model that never stops calling tools. The engine
// does not give up after so many rounds; the caller stops it through ctx,
// here after 100 requests. Every call in the history still has its result.
func TestRunTurnHasNoCap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		if n == 100 {
			cancel() // the caller has had enough
		}
		return modeltest.Calls(open(fmt.Sprintf("call_%d", n), "B"))
	})
	cfg, ran := newTurn(m)
	h := newHistory()

	res, err := engine.RunTurn(ctx, cfg, h, "把 B 盒子一直打开下去。")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if res.Requests != 100 || len(*ran) != 99 {
		t.Fatalf("result %+v, %d calls ran", res, len(*ran))
	}
	if err := modeltest.PairingError(h.ForPrompt()); err != nil {
		t.Fatal(err)
	}
}

// TestRunTurnNotifies: the caller hears each step as it happens: a
// request, its reply and whether another follows, each result.
func TestRunTurnNotifies(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(open("call_1", "A")),
		modeltest.Calls(open("call_2", "C")),
		modeltest.Answer("数字是 7319。"),
	)
	cfg, _ := newTurn(m)
	var got []string
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.RequestSent:
			got = append(got, fmt.Sprintf("request %d: %d items", ev.N, len(ev.Input)))
		case engine.ReplyReceived:
			got = append(got, fmt.Sprintf("reply %d: %d items, follow up %v", ev.N, len(ev.Reply.Output), ev.FollowUp))
		case engine.ToolDone:
			got = append(got, fmt.Sprintf("ran %s: %s", ev.Call.CallID, ev.Output))
		}
	}
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "先打开 A 盒子。"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"request 1: 2 items", "reply 1: 1 items, follow up true", "ran call_1: " + boxes["A"],
		"request 2: 4 items", "reply 2: 1 items, follow up true", "ran call_2: 7319",
		"request 3: 6 items", "reply 3: 1 items, follow up false",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
