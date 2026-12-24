package engine

import "github.com/programming-pupil/kernel-codex/plan"

// PlanUpdate: the model said what it is going to do and how far it is, with
// update_plan (tools.UpdatePlan). It has the whole plan: a client shows the
// last one in place of the one before. Not written down on its own: the
// call is in the history, with the same in it. Codex's PlanUpdate event;
// its app-server passes it on as turn/plan/updated. Lesson 58.
type PlanUpdate struct {
	plan.Update
}

func (PlanUpdate) isEvent() {}
