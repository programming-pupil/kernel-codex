package session

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 83: all that the model has to know as it is now, in one place
// (package worldstate).

// world is all of it, in the order the model is told: the user's own
// instructions (Lesson 82), right after kcodex's; the rules of the directory
// (Lesson 81); where that is (Lesson 80); and the administrator's (Lesson 82),
// last: of two that disagree, the model goes by the later one.
//
// Two things the model is told as well are not here. What the program brings
// comes with the user's words, each time or not at all (Lesson 82): that it is
// not brought does not say that it is gone. And the time is told by how long
// ago it was, not because it is another, which it always is (Lesson 68).
func (tc *turnContext) world() []worldstate.Section {
	c := &tc.cfg
	return []worldstate.Section{
		worldstate.Standing(fragment.DeveloperInstructions, fragment.ForUser(c.DeveloperInstructions)),
		tc.agentsMD(),
		c.environment(),
		worldstate.Standing(fragment.ManagedInstructions, fragment.ForAdmin(c.ManagedInstructions)),
	}
}

// catchUp is what to tell the model, after items, for it to know the world as
// it is: before the user's words as a turn starts, and before each request, for
// what changes while it runs.
func (tc *turnContext) catchUp(items []codexapi.Item) []codexapi.Item {
	return worldstate.Tell(items, tc.world()...)
}
