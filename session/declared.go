package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/declared"
)

// Lesson 85: the tools of a session are in its history, where its first turn
// put them, and what changes is said at the end (package declared).

// declares says whether a session with the history items has its tools there, for
// a turn whose requests go in Responses Lite's way, or not (lite).
//
// The history says it, and Config.IncrementalTools only as long as the model
// has not answered: from then on, moving them would change the start of all
// that comes after. The server would read it anew, and from GPT-6.2 on drop
// the reasoning in it (package history). Codex keeps to the history too, since
// pull request 51480.
func (c *Config) declares(items []codexapi.Item, lite bool) bool {
	if !lite || declared.Any(items) {
		return lite
	}
	return c.IncrementalTools && !slices.ContainsFunc(items, fromModel)
}

// tools are the tools of the request the turn is at, after items; or, if it was
// stopped before it came to one, of the one it would have made.
func (tc *turnContext) tools(items []codexapi.Item) *requestTools {
	if tc.req != nil {
		return tc.req
	}
	cfg, b, _ := tc.cfg.requests(tc.cfg.model())
	return &requestTools{now: cfg.Tools, later: b.later, declared: tc.cfg.declares(items, cfg.ResponsesLite), whole: !tc.cfg.IncrementalExecTools}
}

// changed is what to tell the model of the tools of r, after items.
func (r *requestTools) changed(items []codexapi.Item) []codexapi.Item {
	if !r.declared {
		return nil
	}
	if r.whole {
		return declared.UpdateWhole(items, r.now, r.later)
	}
	return declared.Update(items, r.now, r.later)
}

// fromModel says whether the model wrote it.
func fromModel(it codexapi.Item) bool {
	return it.Role == "assistant" || it.Type == "reasoning" || it.IsToolCall()
}
