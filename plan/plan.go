// Package plan is the model's list of what it is going to do, as
// update_plan gives it: the steps and how far each one is. Lesson 58.
//
// Nothing here does any of the steps, and nothing checks that the model
// does. The list is for whoever watches the turn, who sees what is done
// and what is left, and for programs, which can count it: "2 of 5" is
// there to be read, not to be guessed from a sentence.
//
// It has nothing to do with Codex's Plan mode, in which the model writes a
// proposal and changes no files (a later lesson): update_plan is a to-do
// list, and refused in that mode.
package plan

import (
	"fmt"
	"strings"
)

// How far a step is.
const (
	Pending    = "pending"
	InProgress = "in_progress"
	Completed  = "completed"
)

// Update is one call of update_plan: the whole list as it is now, not only
// what changed. The last one is the plan. Codex's UpdatePlanArgs
// (protocol/src/plan_tool.rs).
type Update struct {
	Explanation string `json:"explanation,omitempty"` // why the plan changed, if the model says
	Steps       []Step `json:"plan"`
}

// Step is one line of the list.
type Step struct {
	Step   string `json:"step"`
	Status string `json:"status"` // Pending, InProgress or Completed
}

// Check says what is wrong with u, in words for the model, or nil: more
// than one step in progress. Codex tells the model of that rule in the
// tool's description and checks nothing; a rule only the description has
// is one the model may break, and a list with two steps under way does not
// say what is going on. What the schema can say, the three statuses, it
// says, and the registry has checked.
func (u Update) Check() error {
	var now []string
	for _, s := range u.Steps {
		if s.Status == InProgress {
			now = append(now, fmt.Sprintf("%q", s.Step))
		}
	}
	if len(now) > 1 {
		return fmt.Errorf("at most one step can be in_progress at a time, these are: %s. The plan is as it was", strings.Join(now, ", "))
	}
	return nil
}

// Done is how many of the steps are completed.
func (u Update) Done() int {
	n := 0
	for _, s := range u.Steps {
		if s.Status == Completed {
			n++
		}
	}
	return n
}
