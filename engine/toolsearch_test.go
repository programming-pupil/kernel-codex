package engine_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestToolSearchTurn: the model looks for a tool, is answered with it, and
// calls it. What was found goes at the end of the input and nowhere else:
// the tools of every request are the same, and each request begins with
// all of the one before, which is what the server's cache goes by. Lesson 65.
func TestToolSearchTurn(t *testing.T) {
	refund := codexapi.NamespaceTool("billing", "Money.", codexapi.Tool{Type: "function", Name: "refund", Parameters: []byte(`{}`)})
	search := modeltest.ToolSearchCall("call_1", `{"query":"refund an order"}`)
	call := modeltest.Call("call_2", "refund", `{}`)
	call.Namespace = "billing"
	m := modeltest.New(t, modeltest.Calls(search), modeltest.Calls(call), modeltest.Answer("退好了。"))
	cfg, _ := newTurn(m)
	cfg.Tools = append(cfg.Tools, codexapi.ToolSearch("Look for tools.", []byte(`{}`)))
	var ran []string
	cfg.RunOutput = func(_ context.Context, call codexapi.Item) (codexapi.Result, bool) {
		ran = append(ran, call.QualifiedName())
		if call.Type == "tool_search_call" {
			return codexapi.Result{Tools: []codexapi.Tool{refund}}, true
		}
		return codexapi.Result{Text: "ok"}, true
	}
	var done []string
	cfg.Notify = func(ev engine.Event) {
		if d, ok := ev.(engine.ToolDone); ok {
			done = append(done, d.Output)
		}
	}
	if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "退款"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"tool_search", "billing.refund"}; !reflect.DeepEqual(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}
	if want := []string{"1 tool: billing.refund", "ok"}; !reflect.DeepEqual(done, want) {
		t.Errorf("ToolDone says %q, want %q", done, want)
	}
	ps := m.Prompts()
	if len(ps) != 3 {
		t.Fatalf("%d requests, want 3", len(ps))
	}
	for i, p := range ps[1:] {
		before := ps[i]
		if !reflect.DeepEqual(p.Tools, before.Tools) {
			t.Errorf("request %d has other tools than request %d", i+2, i+1)
		}
		if len(p.Input) <= len(before.Input) || !reflect.DeepEqual(p.Input[:len(before.Input)], before.Input) {
			t.Errorf("request %d does not begin with all of request %d", i+2, i+1)
		}
	}
	in := ps[1].Input
	if want := []codexapi.Item{search, codexapi.ToolResult(search, codexapi.Result{Tools: []codexapi.Tool{refund}})}; !reflect.DeepEqual(in[len(in)-2:], want) {
		t.Errorf("request 2 ends\n%+v\nwant\n%+v", in[len(in)-2:], want)
	}
}
