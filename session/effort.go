package session

import (
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 24: the effort changes, the cache stays. The server reads a
// request's reasoning.effort into the instructions it puts before the
// input: change it, and every request after has a new prefix, and the
// cache of the whole conversation is lost. A model that reads
// configuration_update items takes the change as an item at the end of
// the input instead: the request's own effort stays what the first
// request sent, and the prefix with it. Codex does this in
// core/src/session/reasoning_effort.rs; kcodex follows it.

// effortPin is the effort the requests of this conversation send at the
// top level, for the model they ask for: pinned by the first turn on a
// model that reads configuration_update items, and kept while the model
// stays, and the conversation is not made short (Lesson 95). Codex's
// ReasoningEffortPin (core/src/state/session.rs).
type effortPin struct {
	mu     sync.Mutex
	model  string // "": none pinned
	effort string
	// answered is the pin the last reply came under. Another model may have been tried
	// since, and pinned its own; the one that answered has the conversation in the cache
	// under this. Lesson 98.
	answered Pinned
}

// knownEfforts are the efforts a configuration_update may carry: the
// API's own words. Codex keeps any other out of the history ("unknown
// custom values"), so that the items it writes there stay ones the
// server knows.
var knownEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "disabled"}

// forTurn is the effort the turn's requests send at the top level, for
// model m, when the turn wants effort (resolved already). If m reads
// configuration_update items, the first turn on m pins effort and records
// an item saying it; a later turn records an item only when its effort
// differs from the last one recorded, and sends the pinned effort all the
// same. It records after the user's input, which it is called after: the
// change belongs to that turn. If m does not read them, or the effort is
// none or one the API does not know, nothing is pinned or recorded, and
// the turn sends effort.
func (p *effortPin) forTurn(tc *turnContext, m models.Info, effort string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !m.SupportsReasoningEffortUpdates || !slices.Contains(knownEfforts, effort) {
		p.model, p.effort = "", ""
		return effort
	}
	last, ok := latestUpdate(tc.history.ForPrompt())
	switch {
	case p.model != m.Slug: // a new baseline: the first turn, or another model
		p.model, p.effort = m.Slug, effort
	case ok && last == effort, !ok && p.effort == effort:
		return p.effort // nothing changed
	}
	update := codexapi.ConfigurationUpdate(effort)
	tc.history.Record(update)
	tc.emit(TurnEvent{engine.InputRecorded{Item: update}})
	return p.effort
}

// now is the effort the next request to m sends at the top level, if it wants
// effort, and is part of no turn: nothing is pinned, or recorded. Lesson 95.
func (p *effortPin) now(m models.Info, effort string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !m.SupportsReasoningEffortUpdates:
	case p.model == m.Slug:
		return p.effort
	case p.answered.Model == m.Slug:
		return p.answered.Effort
	}
	return effort
}

// replied notes that a reply came, to a request with the pin as it is.
func (p *effortPin) replied() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answered = Pinned{Model: p.model, Effort: p.effort}
}

// latestUpdate is the effort of the last configuration_update in items.
func latestUpdate(items []codexapi.Item) (string, bool) {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == "configuration_update" {
			return items[i].Reasoning.Effort, true
		}
	}
	return "", false
}

// updatesView is the history as a turn's requests send it. For a model
// that does not read configuration_update items, it leaves them out: they
// stay in the history, for when the model changes back. For one that
// does, several in a row are one: the last. Codex filters the copy it
// sends the same way, and leaves its history as it is
// (build_responses_request in core/src/client.rs).
type updatesView struct {
	engine.History
	reads bool // the model reads configuration_update items
}

func (v updatesView) ForPrompt() []codexapi.Item {
	in := v.History.ForPrompt()
	out := in[:0]
	for _, it := range in {
		if it.Type == "configuration_update" {
			if !v.reads {
				continue
			}
			if n := len(out); n > 0 && out[n-1].Type == "configuration_update" {
				out[n-1] = it // the later one wins
				continue
			}
		}
		out = append(out, it)
	}
	return out
}
