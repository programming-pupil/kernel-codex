package session

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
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
// compact in core/src/session/turn.rs). kcodex makes it short by itself, too
// (Lesson 96), but with the model the turn asks: not here yet.

// lastTurn is what the session knows of the last regular turn: the model
// it asked for, and how big the context was after its last reply. Codex
// keeps the same: PreviousTurnSettings (core/src/state/session.rs) and the
// usage of the last reply (TokenUsageInfo).
type lastTurn struct {
	model  string // "": no turn has asked a model yet
	tokens int64  // the last reply's total_tokens; 0 before any reply
	items  int    // how many items the history held after that reply
	// first is what the first request had since the conversation began, or was last
	// made short: its reply's input_tokens; 0 before that. Lesson 96.
	first int64
}

// turnLast is the session's lastTurn as a turn sees it: through the
// turn's permit, as the history is, so that a turn left behind cannot
// change it.
type turnLast struct {
	s *Session
	p *permit
}

func (t turnLast) get() (l lastTurn, tools int64) {
	t.p.do(func() { l, tools = t.s.last, t.s.lastTools })
	return l, tools
}

// asked notes that the turn asks model m from now on.
func (t turnLast) asked(m string) { t.p.do(func() { t.s.last.model = m }) }

// replied notes the usage of a reply: how many tokens the server counted,
// with the history as it is now, the reply's items in it, and the tools the
// request had. One without a usage, or with an empty one, notes nothing: what
// it wrote stays with what is to be estimated. Lesson 88.
func (t turnLast) replied(u *codexapi.Usage, tools *requestTools) {
	n := u.Total()
	if n == 0 {
		return
	}
	t.p.do(func() {
		t.s.last.tokens, t.s.last.items = int64(n), t.s.history.Len()
		if t.s.last.first == 0 {
			t.s.last.first = int64(u.InputTokens)
		}
		t.s.lastTools = tools.tokens(t.s.history.ForPrompt())
	})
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
// where kcodex stops only at what the window holds: under that, the model the turn
// asks can do it (makeRoom).
func (tc *turnContext) fits(m models.Info, more []codexapi.Item) error {
	last, _ := tc.last.get()
	if last.model == "" || last.model == m.Slug {
		return nil
	}
	prev := tc.cfg.Lookup(last.model)
	limit := m.UsableContextWindow()
	if limit == 0 || prev.UsableContextWindow() <= limit {
		return nil
	}
	tokens := tc.size(m, more).Total() // Lesson 88
	if tokens < limit {
		return nil
	}
	return &TooLargeError{Model: m.Slug, Previous: last.model, Tokens: tokens, Limit: limit}
}
