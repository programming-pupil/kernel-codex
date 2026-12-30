package session

import (
	"cmp"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 100: what the model was given, and has no more once its conversation is made
// short. Package compact has which of it stays as it is.

// asRead is old, what the turn's model can read of the conversation up to some point, with
// all that is there. A picture that this model does not take is a picture still: another
// may take it.
func (tc *turnContext) asRead(old []codexapi.Item) []codexapi.Item {
	// Read again, it may be nothing: the turn was left behind meanwhile (permit).
	if whole := tc.whole.ForPrompt(); len(whole) >= len(old) {
		return whole[:len(old)]
	}
	return old
}

// asGoesOn is old as compact.Replace is to have it, for m to go on with.
func (tc *turnContext) asGoesOn(m models.Info, old []codexapi.Item) []codexapi.Item {
	// No picture is to wait for a model that takes none, nor for one whose server has just
	// refused the request with it in.
	if _, why := tc.cfg.toolImages(m); why != "" || tc.short.refused != nil {
		old = slices.Clone(old)
		for i, it := range old {
			old[i].OutputParts = without(it.OutputParts, cmp.Or(why, "the request was too long"))
		}
	}
	return tc.foundNow(m, old)
}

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
	_, b := tc.requestsNow(m)
	if len(b.later) == 0 {
		return old
	}
	old = slices.Clone(old)
	for i, it := range old {
		old[i] = asNow(it, b.later)
	}
	return old
}

// requestsNow is what the requests of m have, with the tools of the program as they are
// now: a turn has those it started with.
func (tc *turnContext) requestsNow(m models.Info) (engine.Config, besides) {
	c := tc.cfg
	if now := tc.inForce(); now.toolsets != c.toolsets {
		c.Engine.SetToolset(now.Engine.Toolset())
	}
	cfg, b, _ := c.requests(m) // what the catalog's words cannot do, a turn warns of
	return cfg, b
}
