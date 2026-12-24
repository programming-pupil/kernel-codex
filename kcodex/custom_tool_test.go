package kcodex_test

import (
	"context"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestOwnFreeform, at both layers: a program's own custom tool gets what
// the model wrote, and its answer goes back. Lesson 56.
func TestOwnFreeform(t *testing.T) {
	const sql = "select \"name\"\nfrom users -- <all>"
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			var got string
			query := kcodex.NewFreeform(kcodex.CustomTool("query", "Runs one SQL query.",
				&kcodex.ToolFormat{Type: "grammar", Syntax: "regex", Definition: `(?s)select .+`}),
				func(_ context.Context, input string) (string, error) { got = input; return "3 rows", nil })
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Tools: []kcodex.Tool{query}}},
				modeltest.Calls(modeltest.CustomCall("call_1", "query", sql)), modeltest.Answer("三个。"))
			if _, err := h.Run("有几个用户？"); err != nil {
				t.Fatal(err)
			}
			if got != sql {
				t.Errorf("the tool got %q, want %q", got, sql)
			}
			in := h.Prompts()[1].Input
			if last := in[len(in)-1]; last.Type != "custom_tool_call_output" || last.Output != "3 rows" {
				t.Errorf("the model read %+v", last)
			}
			if spec := h.Prompts()[0].Tools[0]; spec.Type != "custom" || !strings.HasPrefix(spec.Format.Definition, "(?s)") {
				t.Errorf("the model gets %+v", spec)
			}
		})
	}
}
