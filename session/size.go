package session

import (
	"context"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 88: how many tokens the next request has, before it is sent. The
// last reply that came with a usage says how many there were, up to where the
// history was then (lastTurn); package tokencount guesses at what came after.
//
// A count can have more in it than the next request will: the pages a search
// found that the server ran (Lesson 63), which it does not keep; what an earlier
// turn thought, for a model that does not read that again, or another one's. The
// request is then said to be too big, and the next count puts it right.
//
// Where the count ends moves on only with a reply that has one. A reply cut
// off, or stopped, leaves what it wrote in the history and says nothing of how
// much it was: that is estimated until the next count takes it in. Codex had
// it end after the last thing the model wrote, count or no count, and what a
// failed reply had left was never counted at all: sessions were compacted too
// late (pull request 58404, October 2026).

// tokens is about how many tokens the tools take in a request that has items for
// its history: the table beside it; or, if the history tells of them, all that
// does there, and beside it only those the server runs (Lesson 85).
func (r *requestTools) tokens(items []codexapi.Item) int64 {
	n := tokencount.Tools(r.beside())
	if r.declared {
		n += tokencount.Items(items) - tokencount.Items(declared.Without(items))
	}
	return n
}

// beside is what of the tools goes beside the history.
func (r *requestTools) beside() []codexapi.Tool {
	if !r.declared {
		return r.now
	}
	return slices.DeleteFunc(slices.Clone(r.now), func(t codexapi.Tool) bool { return !t.Hosted() })
}

// size is about how big a request is that has items for its history and the
// tools of r. l is the last count, and then what the tools took of it.
//
// The count has the tools in it, wherever they went, so only what they grew by
// since is added; what they shrank by is not taken off, for it is a guess, and
// a request that is said to be too big does less harm than one too small.
func (l lastTurn) size(then int64, items []codexapi.Item, r *requestTools, window int64) tokencount.Size {
	n := tokencount.Size{Counted: l.tokens, Window: window}
	from := min(l.items, len(items)) // 0, as then is, if nothing was counted yet
	n.Estimated = max(r.tokens(items[:from])-then, 0)
	came := items[from:]
	if !r.declared {
		came = declared.Without(came) // as forTools sends it
	}
	n.Estimated += estimate(came, 0)
	return n
}

// size is about how big the turn's next request is, to model m, with more
// added to the history first.
func (tc *turnContext) size(m models.Info, more []codexapi.Item) tokencount.Size {
	return tc.sizeOf(m, slices.Concat(tc.history.ForPrompt(), more))
}

// sizeOf is that of a request with items, which start as the history does.
func (tc *turnContext) sizeOf(m models.Info, items []codexapi.Item) tokencount.Size {
	last, then := tc.last.get()
	return last.size(then, items, tc.req, m.UsableContextWindow())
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

// toolsCounted is what the tools took of the last count, in a session read back
// from its file: those the history tells of, if the model that was asked had
// them from there. Which were beside it the file does not say. They are taken
// not to be in the count, and so are added once more: until the next reply a
// request may be said to be bigger than it is, by the whole table. It would be
// smaller, if they were taken to be those of now and there are more by now.
func (s *Session) toolsCounted() int64 {
	cfg := s.cfg.Load()
	m := cfg.model()
	if cfg.Lookup != nil && s.last.by.model != "" {
		m = cfg.Lookup(s.last.by.model)
	}
	items := s.history.ForPrompt()
	items = items[:min(s.last.items, len(items))]
	r := cfg.requestTools(m, items)
	r.now = nil
	return r.tokens(items)
}

// contextSizeOp asks the loop for the size; reply has room for the one answer.
type contextSizeOp struct{ reply chan tokencount.Size }

func (contextSizeOp) isOp() {}

// ContextSize is about how many tokens the next request would have, with the
// settings in force: the history as it is, what the last reply counted of it
// and a guess at the rest. What the next turn puts in first is not in it: the
// user's words, and, before the first turn, all that kcodex tells the model.
//
// It waits for what was submitted before it. While a turn runs it says how far
// that has come; what each of its requests had is in engine.RequestSent.
// Lesson 88.
func (s *Session) ContextSize(ctx context.Context) (tokencount.Size, error) {
	reply := make(chan tokencount.Size, 1)
	if err := s.send(ctx, submission{id: s.nextID(), op: contextSizeOp{reply}}); err != nil {
		return tokencount.Size{}, err
	}
	return answer(s, reply)
}

// contextSize is ContextSize, in the loop. A turn that runs writes the history
// through its permit, so that is how it is read meanwhile.
func (s *Session) contextSize() tokencount.Size {
	cfg := s.cfg.Load()
	m := cfg.model()
	var size tokencount.Size
	measure := func() {
		items := s.history.ForPrompt()
		size = s.last.size(s.lastTools, items, cfg.requestTools(m, items), m.UsableContextWindow())
	}
	if s.active != nil {
		s.active.permit.do(measure)
	} else {
		measure()
	}
	return size
}
