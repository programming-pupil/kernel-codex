package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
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
	json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}`))

// newTurn returns a config with the fake model m and open_box, and the
// list the calls it runs go into.
func newTurn(m *modeltest.Model) (engine.Config, *[]string) {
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
