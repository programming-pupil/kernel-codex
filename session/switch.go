package session

import (
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 35: the model changes between two turns, and the history the
// old one built may not fit the new one: its window is smaller. A model's
// window is the one its catalog entry gives, which may be less than what
// the server takes: 272,000 tokens for gpt-6-luna in the bundled catalog,
// 1,050,000 on its model page. The client goes by the catalog, as Codex
// does. Past the server's own, a request fails (context_length_exceeded),
// and so does every turn after it on that model. So a turn on another
// model first works out whether the history fits there, and sends nothing
// if it does not.
//
// Codex does not give up: it compacts the history first, with the old
// model, which can still read all of it (maybe_run_previous_model_inline_
// compact in core/src/session/turn.rs). kcodex compacts nothing yet; the
// lessons on compaction add it here.

// lastTurn is what the session knows of the last regular turn: the model
// it asked for, and how big the context was after its last reply. Codex
// keeps the same: PreviousTurnSettings (core/src/state/session.rs) and the
// usage of the last reply (TokenUsageInfo).
type lastTurn struct {
	model  string // "": no turn has asked a model yet
	tokens int64  // the last reply's total_tokens; 0 before any reply
	items  int    // how many items the history held after that reply
}

// turnLast is the session's lastTurn as a turn sees it: through the
// turn's permit, as the history is, so that a turn left behind cannot
// change it.
type turnLast struct {
	l *lastTurn
	h *history.History
	p *permit
}

func (t turnLast) get() lastTurn {
	var l lastTurn
	t.p.do(func() { l = *t.l })
	return l
}

// asked notes that the turn asks model m from now on.
func (t turnLast) asked(m string) { t.p.do(func() { t.l.model = m }) }

// replied notes the usage of a reply: total tokens, with the history as
// it is now, the reply's items in it.
func (t turnLast) replied(tokens int64) {
	t.p.do(func() { t.l.tokens, t.l.items = tokens, t.h.Len() })
}

// TooLargeError is why a turn sent nothing: the model changed to one with
// a smaller window, and the conversation, as the last reply counted it
// and with what came after, does not fit in what that window leaves for
// the input (models.Info.UsableContextWindow). The turn recorded the
// user's input and ended; nothing else changed. Back on Previous, it
// fits.
type TooLargeError struct {
	Model    string // the model the turn asked for
	Previous string // the model of the turn before
	Tokens   int64  // about how many tokens the conversation holds
	Limit    int64  // how many Model takes
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("the conversation holds about %d tokens, more than %s takes (%d): "+
		"switch back to %s, which holds it", e.Tokens, e.Model, e.Limit, e.Previous)
}

// fits says whether the history, with more, which the turn is about to add to
// it, fits the window of m, the model the turn asks for, if the model changed
// since the last turn to one with a smaller window: nil if it does, or if there
// is nothing to check (the first turn, the same model, a window as big or
// bigger), a *TooLargeError if not. Codex checks the same case, a model that
// changed to a smaller window; it compacts already at the new model's
// compaction line (auto_compact_token_limit), since it would soon anyway,
// where kcodex, which cannot, stops only at what the window holds.
func (tc *turnContext) fits(m models.Info, more []codexapi.Item) error {
	last := tc.last.get()
	if last.model == "" || last.model == m.Slug {
		return nil
	}
	prev := tc.cfg.Lookup(last.model)
	limit := m.UsableContextWindow()
	if limit == 0 || prev.UsableContextWindow() <= limit {
		return nil
	}
	tokens := last.tokens + estimate(slices.Concat(tc.history.ForPrompt(), more), last.items)
	if tokens < limit {
		return nil
	}
	return &TooLargeError{Model: m.Slug, Previous: last.model, Tokens: tokens, Limit: limit}
}

// estimate is about how many tokens the items from the from-th on take, the
// ones no reply has counted yet. Lesson 88 went from a token for every 4 bytes
// of their JSON to what tokencount says of each.
func estimate(items []codexapi.Item, from int) int64 {
	var n int64
	for _, it := range items[min(from, len(items)):] {
		n += itemTokens(it)
	}
	return n
}

// itemTokens is about how many tokens item it takes.
func itemTokens(it codexapi.Item) int64 { return tokencount.Item(it) }
