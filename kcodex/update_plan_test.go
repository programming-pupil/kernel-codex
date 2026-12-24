package kcodex_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestUpdatePlan, at both layers: each plan is an event, between the call's
// start and its end, and what the model reads says nothing new. A plan
// refused is no event. Lesson 58.
func TestUpdatePlan(t *testing.T) {
	call := func(id string, statuses ...string) modeltest.Reply {
		var steps []string
		for i, s := range statuses {
			steps = append(steps, `{"step":"`+string(rune('A'+i))+`","status":"`+s+`"}`)
		}
		return modeltest.Calls(modeltest.Call(id, "update_plan", `{"plan":[`+strings.Join(steps, ",")+`]}`))
	}
	for _, l := range kcodextest.Layers {
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Tools: []kcodex.Tool{kcodex.UpdatePlan()}}},
			call("c1", "in_progress", "pending"),
			call("c2", "in_progress", "in_progress"),
			call("c3", "completed", "completed"),
			modeltest.Answer("做完了。"))
		if _, err := h.Run("分两步做"); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, line := range strings.Split(h.Timeline(), "\n") {
			_, what, _ := strings.Cut(line, "s  ") // after the time
			if strings.HasPrefix(what, "plan:") || strings.HasPrefix(what, "tool update_plan") {
				got = append(got, what)
			}
		}
		want := []string{
			"tool update_plan started (c1)", "plan: 0 of 2 steps done", "tool update_plan done (c1): Plan updated",
			"tool update_plan started (c2)", "tool update_plan done (c2): error: at most one step can be in_progress",
			"tool update_plan started (c3)", "plan: 2 of 2 steps done", "tool update_plan done (c3): Plan updated",
		}
		if len(got) != len(want) || !slices.EqualFunc(got, want, strings.HasPrefix) {
			t.Errorf("%s:\n got %s\nwant %s", l, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	}
}
