package session

import (
	"cmp"
	"context"
	"errors"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 89: the session's account. Every request it sends goes through
// book, whoever sends it: a turn (Config.Billed), a warmup, a search, a
// picture. The account does not go through the turn's permit: a turn left
// behind has nothing to say any more (Lesson 11), but what it sent is paid
// for.

// Spent is a request the session sent, as soon as it is known what it cost,
// or that it will not be. Event.ID is the turn it was sent in, "" if none
// ran. Codex sends its clients a TokenCount, with the last usage and the
// total, and nothing of a request without one.
type Spent struct {
	Entry spend.Entry
	// Session is the account of all the session has sent, this one in it.
	Session spend.Account
}

func (Spent) isMsg() {}

// account is the session's spend.Account, for whoever sends a request: they
// run side by side.
type account struct {
	mu   sync.Mutex
	a    spend.Account
	here spend.Account // what this Session sent of it: not what was read back
}

// Spent is what the session has used so far, the requests in the file it was
// resumed from among it. A fork starts from nothing: what is in its history
// was paid for by the session it was forked from.
func (s *Session) Spent() spend.Account {
	s.account.mu.Lock()
	defer s.account.mu.Unlock()
	return s.account.a.Clone()
}

// SpentHere is what this Session has used itself, since it was started,
// resumed or forked: of Spent, all but what its file had already.
func (s *Session) SpentHere() spend.Account {
	s.account.mu.Lock()
	defer s.account.mu.Unlock()
	return s.account.here.Clone()
}

// book puts e in the account, and in the file, and says so. The lock is held
// all the while: the lines, the events and the totals in them come in one
// order.
func (s *Session) book(e spend.Entry) {
	e.Provider = s.cfg.Load().Provider
	s.account.mu.Lock()
	defer s.account.mu.Unlock()
	s.account.a.Add(e)
	s.account.here.Add(e)
	s.persist(spend.Line(s.id, e))
	s.events.push(Event{ID: e.Turn, Msg: Spent{Entry: e, Session: s.account.a.Clone()}})
}

// bookIn is book for what the turn's tools send: the entries are the turn's.
func (tc *turnContext) bookIn() func(spend.Entry) {
	return func(e spend.Entry) {
		e.Turn = tc.id
		tc.book(e)
	}
}

// billed books a turn's request, and what it was for. sent is about how big it was.
func (tc *turnContext) billed(p spend.Purpose, b engine.Bill, sent tokencount.Size) {
	if b.Ending == engine.NotTaken {
		return
	}
	e := entry(p, b.Usage, b.Searches)
	e.Turn, e.Model, e.Tier = tc.id, b.Model, b.Tier
	if e.Counts == nil {
		e.Unsaid, e.Guess = why(b.Ending), spend.Counts{Input: sent.Total(), Output: b.Wrote}
	}
	tc.book(e)
}

// billedWarmup books a warmup, which belongs to no turn. sent is about how
// big it was; nothing comes back but its bill. Codex reads a warmup to its
// end, and books none of it.
func (s *Session) billedWarmup(b engine.Bill, sent int64) {
	e := entry(spend.Warmup, b.Usage, 0)
	e.Model, e.Tier = b.Model, b.Tier
	if e.Counts == nil {
		e.Unsaid, e.Guess.Input = why(b.Ending), sent
	}
	s.book(e)
}

// why is how a request ended that nobody knows the cost of.
func why(how engine.Ending) string {
	if how == engine.Whole {
		return noUsage
	}
	return string(how)
}

// noUsage is why a reply that came whole has no counts: the server left them
// out. Some do; Codex's issue 37138 is about one.
const noUsage = "not reported"

// entry is a request the server gave u for.
func entry(p spend.Purpose, u *codexapi.Usage, searches int) spend.Entry {
	e := spend.Entry{For: p, Counts: spend.Of(u)}
	if e.Counts != nil {
		e.Counts.Searches = int64(searches)
	}
	return e
}

// unsaid is why nobody knows what a request cost that ended with err, for
// one that is not a turn's; "" if the server never took it up.
func unsaid(ctx context.Context, err error) string {
	var se *codexapi.StreamError
	switch {
	case model.NotTaken(err):
		return ""
	case errors.As(err, &se):
		return string(engine.Failed)
	case ctx.Err() != nil:
		return string(engine.Stopped)
	}
	return string(engine.CutOff)
}

// drew books a request for a picture. The Images API counts its own tokens,
// and has a price for each kind: words in, pictures in, a picture out.
func (d *turnDrawing) drew(ctx context.Context, req codexapi.ImageRequest, reply *codexapi.ImageReply, err error) {
	e := spend.Entry{For: spend.Image, Model: req.Model}
	switch {
	case err != nil:
		if e.Unsaid = unsaid(ctx, err); e.Unsaid == "" {
			return
		}
	case reply.Usage.InputTokens+reply.Usage.OutputTokens <= 0:
		e.Unsaid = noUsage
	default:
		u := reply.Usage
		e.Model = cmp.Or(reply.Model, req.Model)
		e.Counts = &spend.Counts{Input: int64(max(u.InputTokens, 0)), Pictures: int64(max(u.InputTokensDetails.ImageTokens, 0)), Output: int64(max(u.OutputTokens, 0))}
	}
	d.book(e)
}

// searched books a search. The reply does not say what it cost, nor does the
// pricing page (read 2026-12-30), which has a price for the searches the
// server runs by itself: so it is one more nobody can say it of.
func (s *turnSearch) searched(ctx context.Context, err error) {
	e := spend.Entry{For: spend.Search, Unsaid: noUsage}
	if err != nil {
		if e.Unsaid = unsaid(ctx, err); e.Unsaid == "" {
			return
		}
	}
	s.book(e)
}
