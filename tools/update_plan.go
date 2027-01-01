package tools

import (
	"context"
	"encoding/json"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/plan"
)

// UpdatePlan is update_plan: the model says which steps it is going to
// take and how far it is, and the turn tells whoever watches (Turn.Plan).
// That is all it does. The model learns nothing from the answer: what a
// tool like this is good for is what its arguments say. Lesson 58.
//
// A call costs a request when the model makes no other call with it, and
// the description costs its tokens in every request. Codex gives the
// model update_plan only if the config says so ([tools.update_plan]
// enabled = true), since August 2026; so does kcodex exec.
func UpdatePlan() Tool { return Free(updatePlan{}) }

// updatePlanSpec is Codex's, word for word
// (core/src/tools/handlers/plan_spec.rs). The description says what a call
// holds, and nothing of when to make one: Codex moved that out of it, into
// the instructions, in August 2025 (openai/codex#2261).
var updatePlanSpec = codexapi.Tool{
	Type: "function", Name: "update_plan", Strict: false,
	Description: "Updates the task plan.\n" +
		"Provide an optional explanation and a list of plan items, each with a step and status.\n" +
		"At most one step can be in_progress at a time.\n",
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"explanation":{"type":"string","description":"Optional explanation for this plan update."},` +
		`"plan":{"type":"array","description":"The list of steps","items":{"type":"object","properties":{` +
		`"status":{"type":"string","description":"Step status.","enum":["pending","in_progress","completed"]},` +
		`"step":{"type":"string","description":"Task step text."}},` +
		`"required":["step","status"],"additionalProperties":false}}` +
		`},"required":["plan"],"additionalProperties":false}`),
}

type updatePlan struct{}

func (updatePlan) Spec() codexapi.Tool { return updatePlanSpec }

func (updatePlan) Handle(_ context.Context, call Call) (string, error) {
	var u plan.Update
	if err := decodeArguments(call.Arguments, &u); err != nil {
		return "", err
	}
	if err := u.Check(); err != nil {
		return "", err
	}
	if call.Turn.Plan != nil {
		call.Turn.Plan(u)
	}
	return "Plan updated", nil
}
