package tools_test

import (
	"context"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestRegistryRunsATurn: the engine of the last lesson, unchanged, takes
// both halves from one registry: the descriptions for every request, and
// Run for every call. One reply calls a tool that does not exist, a tool
// that panics and a tool that works; each gets one result, in the order
// of the calls, and the turn goes on to the answer.
func TestRegistryRunsATurn(t *testing.T) {
	r := tools.MustRegistry(add(), digit())
	m := modeltest.New(t,
		modeltest.Calls(
			modeltest.Call("call_1", "rm", `{"path":"go.mod"}`),
			modeltest.Call("call_2", "digit", `{"n":7}`),
			modeltest.Call("call_3", "add", `{"a":1,"b":2}`)),
		modeltest.Answer("1 加 2 是 3；rm 没有，digit 出了错。"),
	)
	var h history.History
	res, err := engine.RunTurn(context.Background(), engine.Config{
		Model:     m,
		ModelName: "fake",
		Tools:     r.Specs(),
		RunTool:   r.Run,
	}, &h, "试试这几个工具。")
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 2 {
		t.Errorf("sent %d requests, want 2", res.Requests)
	}
	for i, p := range m.Prompts() {
		if got := names(p.Tools); !slices.Equal(got, []string{"add", "digit"}) {
			t.Errorf("request %d: tools %v, want [add digit]", i+1, got)
		}
	}
	var outputs []string
	for _, it := range h.ForPrompt() {
		if it.Type == "function_call_output" {
			outputs = append(outputs, it.CallID+" "+it.Output)
		}
	}
	want := []string{
		"call_1 error: unknown tool rm",
		"call_2 error: digit panicked: runtime error: index out of range [7] with length 3",
		"call_3 |||",
	}
	if !slices.Equal(outputs, want) {
		t.Errorf("results:\n%q\nwant\n%q", outputs, want)
	}
	if err := modeltest.PairingError(h.ForPrompt()); err != nil {
		t.Error(err)
	}
}
