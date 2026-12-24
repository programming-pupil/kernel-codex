package plan_test

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/plan"
)

func TestCheck(t *testing.T) {
	step := func(status string) plan.Step { return plan.Step{Step: status + " one", Status: status} }
	for _, tt := range []struct {
		name  string
		steps []plan.Step
		done  int
		err   string
	}{
		{"none", nil, 0, ""},
		{"none under way", []plan.Step{step(plan.Pending), step(plan.Completed)}, 1, ""},
		{"one", []plan.Step{step(plan.Completed), step(plan.Completed), step(plan.InProgress), step(plan.Pending)}, 2, ""},
		{"two", []plan.Step{step(plan.InProgress), step(plan.Completed), {Step: "tests", Status: plan.InProgress}}, 1,
			`at most one step can be in_progress at a time, these are: "in_progress one", "tests". The plan is as it was`},
	} {
		u := plan.Update{Steps: tt.steps}
		got := ""
		if err := u.Check(); err != nil {
			got = err.Error()
		}
		if got != tt.err || u.Done() != tt.done {
			t.Errorf("%s: %d done, error %q; want %d, %q", tt.name, u.Done(), got, tt.done, tt.err)
		}
	}
}
