package tools_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/plan"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestUpdatePlan: a plan that is one goes to the turn, whole; one that is
// not goes back to the model, which reads what is wrong, and to nobody
// else.
func TestUpdatePlan(t *testing.T) {
	r := tools.MustRegistry(tools.UpdatePlan())
	for _, tt := range []struct {
		name, args, out string
		want            *plan.Update
	}{
		{"a plan", `{"explanation":"先看再改","plan":[{"step":"看代码","status":"completed"},{"step":"改","status":"in_progress"}]}`,
			"Plan updated", &plan.Update{Explanation: "先看再改", Steps: []plan.Step{{Step: "看代码", Status: plan.Completed}, {Step: "改", Status: plan.InProgress}}}},
		{"an empty one", `{"plan":[]}`, "Plan updated", &plan.Update{Steps: []plan.Step{}}},
		{"two under way", `{"plan":[{"step":"A","status":"in_progress"},{"step":"B","status":"in_progress"}]}`,
			`error: at most one step can be in_progress at a time, these are: "A", "B". The plan is as it was`, nil},
		{"no such status", `{"plan":[{"step":"A","status":"done"}]}`,
			"error: the arguments do not fit the schema of update_plan:\n", nil},
		{"no plan", `{"explanation":"x"}`,
			"error: the arguments do not fit the schema of update_plan:\n", nil},
	} {
		var got *plan.Update
		ctx := tools.WithTurn(t.Context(), tools.Turn{Plan: func(u plan.Update) { got = &u }})
		out, ok := r.RunCall(ctx, codexapi.Item{Type: "function_call", CallID: "c1", Name: "update_plan", Arguments: tt.args})
		if !strings.HasPrefix(out, tt.out) || ok != (tt.want != nil) || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s:\n got %q, %v, told %+v\nwant %q, told %+v", tt.name, out, ok, got, tt.out, tt.want)
		}
	}
	// A program that runs the tool by itself has nobody to tell.
	if out, ok := r.RunCall(t.Context(), codexapi.Item{Type: "function_call", CallID: "c1", Name: "update_plan", Arguments: `{"plan":[]}`}); out != "Plan updated" || !ok {
		t.Errorf("without a turn: %q, %v", out, ok)
	}
}
