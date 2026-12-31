package session

import (
	"fmt"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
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
// That is with auto_compaction off. With it on, the history is made short first,
// by the old model, which can still read all of it (Lesson 98).

// lastTurn is what the session knows of the last reply: who gave it, and how big the
// context was after it. Codex keeps the same: PreviousTurnSettings
// (history/src/compaction_resume_metadata.rs) and the usage of the last reply
// (TokenUsageInfo).
type lastTurn struct {
	by     answerer
	tokens int64 // the last reply's total_tokens; 0 before any reply
	items  int   // how many items the history held after that reply
	// first is what the first request had since the conversation began, or was last
	// made short: its reply's input_tokens; 0 before that. Lesson 96.
	first int64
}

// lastRead is what the last request had that was answered: the first so many items of the
// history, and how many tokens the server counted in it, 0 if it said nothing. That is what
// the server has in its cache. No items: nobody knows, or they are not what they were. It is
// not in the session's file. Lesson 104.
type lastRead struct {
	items  int
	tokens int64
	// cached is how many of those it has in its cache since then, by its own count: it found them
	// there, or put them there. 0: it says nothing of that, and maybe has no cache. Lesson 105.
	cached int64
	// keeps: it has said that it put something there. Of OpenAI's models only those say so that
	// keep it for half an hour, from GPT-5.6 on; of any other nobody knows for how long. Lesson 105.
	keeps bool
}

// answerer is a model that has answered in this conversation, and what its turn asked it
// with. It can read all there was up to its reply, and the server has that in its cache for
// it: for a request that starts the same, down to these.
//
// Codex notes the model as the turn starts, before anything is sent. So one that the server
// does not have, or does not let this key use, is the model before as soon as it was tried;
// the next turn, on a model that works, has it sum up the conversation, fails, and notes
// nothing new: neither to switch again, nor to resume, nor to fork gets out of it
// (openai/codex#54423). Lesson 98.
type answerer struct {
	model string // "": none has answered yet
	// effort and summary are the settings': "" for those left to the model.
	effort, summary string
	program         string // the access program it was asked under (Lesson 37)
	compHash        string // its catalog entry's; "": it says nothing, or a file from before Lesson 98
	// provider is whose model it is, "" for OpenAI's: another's of the same name is another.
	// Lesson 108.
	provider string
}

// answerer is the model the turn asks, m, as it asks it.
func (tc *turnContext) answerer(m models.Info) answerer {
	st := tc.cfg.Settings()
	return answerer{model: st.Model, effort: st.Effort, summary: st.Summary, program: tc.asks, compHash: m.CompHash, provider: tc.cfg.elsewhere()}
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

// sent is Session.kept and lastBeside. Lesson 101.
func (t turnLast) sent() (kept promptcache.Kept, beside []codexapi.Tool) {
	t.p.do(func() { kept, beside = t.s.kept, t.s.lastBeside })
	return kept, beside
}

// warmed is settleWarm for the turn, which waited for w. Lesson 105.
func (t turnLast) warmed(w *warmup) {
	if w.read() {
		t.p.do(func() { t.s.kept = w.kept(t.s.kept) })
	}
}

// read is Session.lastRead. Lesson 104.
func (t turnLast) read() (r lastRead) {
	t.p.do(func() { r = t.s.lastRead })
	return r
}

// replied notes who gave a reply, and its usage: how many tokens the server counted,
// with the history as it is now, the reply's items in it, and the tools the
// request had. Of one without a usage, or with an empty one, only who: what
// it wrote stays with what is to be estimated. Lesson 88. read is how many items of the
// history the request had, and at when it was sent: that is when the server read them, however
// long it wrote after that (Lesson 105).
func (t turnLast) replied(by answerer, u *codexapi.Usage, tools *requestTools, read int, at time.Time) {
	n := u.Total()
	t.p.do(func() {
		var in codexapi.Usage
		if u != nil {
			in = *u
		}
		found, keeps := in.InputTokensDetails, t.s.lastRead.keeps && by.model == t.s.last.by.model
		t.s.last.by, t.s.kept, t.s.lastBeside = by, t.s.kept.Asked(at, found.CachedTokens), tools.beside() // Lesson 101
		t.s.lastRead = lastRead{items: read, cached: int64(found.CachedTokens + found.CacheWriteTokens), keeps: keeps || found.CacheWriteTokens > 0}
		if n == 0 {
			return
		}
		t.s.lastRead.tokens = int64(u.InputTokens)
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
// the input (models.Info.UsableContextWindow); and nobody makes it
// short unasked, for auto_compaction is off (Lesson 98). The turn recorded the
// user's input and ended; nothing else changed.
type TooLargeError struct {
	Model    string // the model the turn asked for
	Previous string // the model that answered last
	Tokens   int64  // about how many tokens the conversation holds
	Limit    int64  // how many Model takes
	// Gone: Previous could not be asked any more, when it was tried last. Lesson 98.
	Gone bool
}

func (e *TooLargeError) Error() string {
	s := fmt.Sprintf("the conversation holds about %d tokens, more than %s takes (%d), and auto_compaction is off: ", e.Tokens, e.Model, e.Limit)
	if e.Gone {
		return s + fmt.Sprintf("make it short (kcodex exec compact); %s, which has read all of it, does not answer any more", e.Previous)
	}
	return s + fmt.Sprintf("make it short (kcodex exec compact: %s, which has read all of it, sums it up), or switch back to %[1]s", e.Previous)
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
	if last.by.model == "" || last.by.model == m.Slug {
		return nil
	}
	prev := tc.cfg.Lookup(last.by.model)
	limit := m.UsableContextWindow()
	if limit == 0 || prev.UsableContextWindow() <= limit {
		return nil
	}
	tokens := tc.size(m, more).Total() // Lesson 88
	if tokens < limit {
		return nil
	}
	return &TooLargeError{Model: m.Slug, Previous: last.by.model, Tokens: tokens, Limit: limit, Gone: tc.absent.has(last.by.model)}
}
