package engine_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 67: the tools change between two requests of a turn.

// boxTools are tools whose results say which set of them ran the call.
func boxTools(set string, names ...string) engine.Toolset {
	var ts engine.Toolset
	for _, n := range names {
		ts.Tools = append(ts.Tools, codexapi.FunctionTool(n, set, []byte(`{"type":"object"}`)))
	}
	ts.RunTool = func(_ context.Context, call codexapi.Item) string { return set + " ran " + call.Name }
	return ts
}

// once hands out ts the first time ready says so, then nil.
func once(ready func() bool, ts engine.Toolset) func() *engine.Toolset {
	done := false
	return func() *engine.Toolset {
		if done || !ready() {
			return nil
		}
		done = true
		return &ts
	}
}

func offered(ts []codexapi.Tool) string {
	var s []string
	for _, t := range ts {
		s = append(s, t.Description+" "+t.Name)
	}
	return fmt.Sprint(s)
}

// TestRetool: the tools are asked for before each request; new ones are
// in that request and those after, and run their calls. The calls of a
// reply that came before are run by the tools it was given, those that
// start after the change was made too.
func TestRetool(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("c1", "look", "{}"), modeltest.Call("c2", "take", "{}")),
		modeltest.Calls(modeltest.Call("c3", "look", "{}")),
		modeltest.Answer("好了。"))
	cfg := engine.Config{Model: m, ModelName: "fake"}
	old := boxTools("old", "look", "take")
	changed := false
	old.RunTool = func(_ context.Context, call codexapi.Item) string {
		changed = true // while c1 runs; c2 has not started: each runs alone
		return "old ran " + call.Name
	}
	cfg.SetToolset(old)
	cfg.Retool = once(func() bool { return changed }, boxTools("new", "look"))
	h := newHistory()
	if _, err := engine.RunTurn(t.Context(), cfg, h, "看看"); err != nil {
		t.Fatal(err)
	}
	var had, ran []string
	for _, p := range m.Prompts() {
		had = append(had, offered(p.Tools))
	}
	for _, it := range h.ForPrompt() {
		if it.Type == "function_call_output" {
			ran = append(ran, it.CallID+" "+it.Output)
		}
	}
	if want := []string{"[old look old take]", "[new look]", "[new look]"}; !slices.Equal(had, want) {
		t.Errorf("the requests had %q, want %q", had, want)
	}
	if want := []string{"c1 old ran look", "c2 old ran take", "c3 new ran look"}; !slices.Equal(ran, want) {
		t.Errorf("the calls: %q, want %q", ran, want)
	}
}

// TestRetoolAfterInput: tools put in just before input came in are in the
// request that carries the input: they are asked for after it is taken.
func TestRetoolAfterInput(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("c1", "A")), modeltest.Answer("好了。"))
	cfg, _ := newTurn(m)
	changed, takes := false, 0
	cfg.Pending = func() []codexapi.Item {
		if takes++; takes != 2 {
			return nil
		}
		changed = true // the new tools, then the words, as the turn asks what came in
		return []codexapi.Item{codexapi.UserMessage("现在可以拿了")}
	}
	cfg.Retool = once(func() bool { return changed }, boxTools("new", "take"))
	if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "A 里有什么"); err != nil {
		t.Fatal(err)
	}
	p := m.Prompts()[1]
	if got := says(p.Input); got[len(got)-1] != "user 现在可以拿了" || offered(p.Tools) != "[new take]" {
		t.Errorf("the request with %q has the tools %s, want the new ones", got[len(got)-1], offered(p.Tools))
	}
}

// TestRetoolRetry: a request sent again after an error is a new request:
// it has the tools of now.
func TestRetoolRetry(t *testing.T) {
	down := &codexapi.APIError{StatusCode: 503, Message: "overloaded"}
	m := modeltest.New(t, modeltest.Fail(down), modeltest.Answer("好了。"))
	cfg, _ := newTurn(m)
	cfg.Retry = engine.Retry{Max: 1, Wait: func(int) time.Duration { return 0 }}
	asked := 0
	cfg.Retool = once(func() bool { asked++; return asked == 2 }, boxTools("new", "take"))
	if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "A 里有什么"); err != nil {
		t.Fatal(err)
	}
	if ps := m.Prompts(); offered(ps[1].Tools) != "[new take]" {
		t.Errorf("sent again with %s, want the new ones", offered(ps[1].Tools))
	}
}

// TestRetoolChoice: new tools that the tool_choice does not fit end the
// turn, as they would have before its first request: none goes out.
func TestRetoolChoice(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("c1", "A")))
	cfg, _ := newTurn(m)
	cfg.ToolChoice = &codexapi.ToolChoice{Allowed: []string{"open_box"}}
	asked := 0
	cfg.Retool = once(func() bool { asked++; return asked == 2 }, boxTools("new", "take"))
	res, err := engine.RunTurn(t.Context(), cfg, newHistory(), "A 里有什么")
	want := cfg.ToolChoice.Check(boxTools("new", "take").Tools)
	if want == nil || err == nil || err.Error() != want.Error() || res.Requests != 1 {
		t.Errorf("%d requests, %v; want 1, and %v", res.Requests, err, want)
	}
}

// TestToolsetWhole: each field of Toolset is a field of Config, and comes
// and goes with the others: one left out would have the calls of the new
// tools handled as those of the old.
func TestToolsetWhole(t *testing.T) {
	var none engine.Config
	some := engine.Config{
		Tools:            []codexapi.Tool{openBox},
		RunTool:          func(context.Context, codexapi.Item) string { return "" },
		RunCall:          func(context.Context, codexapi.Item) (string, bool) { return "", false },
		RunOutput:        func(context.Context, codexapi.Item) (codexapi.Result, bool) { return codexapi.Result{}, false },
		Parallel:         func(string) bool { return false },
		FinishesOnCancel: func(string) bool { return false },
		MakesCalls:       func(string) bool { return false },
		Watch:            func(string) func(string) string { return nil },
		Approval:         func(context.Context, codexapi.Item) approval.Request { return approval.Request{} },
	}
	ts := some.Toolset()
	none.SetToolset(ts)
	for _, f := range reflect.VisibleFields(reflect.TypeFor[engine.Toolset]()) {
		from, taken, put := reflect.ValueOf(some).FieldByName(f.Name), reflect.ValueOf(ts).FieldByName(f.Name), reflect.ValueOf(none).FieldByName(f.Name)
		if !from.IsValid() || from.IsNil() {
			t.Fatalf("%s: not a field of Config, or not set by this test", f.Name)
		}
		if taken.Pointer() != from.Pointer() || put.Pointer() != from.Pointer() {
			t.Errorf("%s is left out", f.Name)
		}
	}
}
