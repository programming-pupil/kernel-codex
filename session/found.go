package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 100: what the model was given, and has no more once its conversation is made
// short. Package compact has which of it stays as it is.

// foundNow is old with the tools that searches found as they are now, for m: those stay
// in the short conversation (compact.Replace), and it is a new one from its start. In the
// long one, what was sent is left as it was sent, and what has changed since is told at
// its end (package declared), or seen to in the view (loadsView). Were they taken over as
// they were, the first thing the model read after the summary would be that they are
// others now, or gone.
//
// A model that does not search does not see them, and nothing is known here of how they
// are for one that does: they stay as they were, for the user may go back to that.
func (tc *turnContext) foundNow(m models.Info, old []codexapi.Item) []codexapi.Item {
	found := func(it codexapi.Item) bool { return len(it.LoadedTools()) > 0 }
	if !slices.ContainsFunc(old, found) {
		return old
	}
	c := tc.cfg
	if now := tc.inForce(); now.toolsets != c.toolsets {
		c.Engine.SetToolset(now.Engine.Toolset())
	}
	_, b, _ := c.requests(m) // what the catalog's words cannot do, a turn warns of
	if len(b.later) == 0 {
		return old
	}
	old = slices.Clone(old)
	for i, it := range old {
		old[i] = asNow(it, b.later)
	}
	return old
}
