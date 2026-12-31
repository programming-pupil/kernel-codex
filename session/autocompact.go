package session

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 96: the conversation is made short without being told to. When is one
// question, and has one answer (compact.Line); this is where a turn asks it: before
// its first request, and between any two.

// refills is how often in a row a turn may have the conversation made short only
// for it to be too long again one reply later. Then the turn stops. Codex goes on:
// "as long as compaction works well in getting us way below the token limit, we
// shouldn't worry about being in an infinite loop" (core/src/session/turn.rs). It
// does not always. There is a report of a session compacted 37 times within an hour
// (openai/codex#59534), and one where the client made out that there was room by
// then, each time, and the server counted otherwise (#70790). So what counts here is
// not what kcodex makes of the size, but what comes of it. Claude Code stops after a
// few times as well ("Autocompact is thrashing").
const refills = 3

// shortenings are how a turn fared with making the conversation short.
type shortenings struct {
	tried   bool // it was made short in this turn, or that did not make it shorter
	replies int  // how many the turn got since
	inVain  int  // how often in a row it was too long again after one
	// stays is how big the request was that no summary made shorter: the line is for
	// what comes after it (compact.Line.Above). 0: there was none.
	stays  int64
	warned bool // that what stays is over the line
	// refused is why the server would not take the turn's last request, that being too
	// long; nil: it took it, or the conversation was made shorter since. Lesson 97.
	refused *rejection
	// unproven is what the turn's model refused before another one summed the conversation
	// up. It says how much that model takes once it has taken a shorter one (windows.refused);
	// till then, how much to leave for it (keeps). Lesson 98.
	unproven *rejection
	// thoughtless is how often the server could not open a thought. Lesson 103.
	thoughtless int
	// noFile says that what tools returned could not be saved, and so not made short: the
	// turn does not try again. Lesson 101.
	noFile bool
}

// look is a look at how big the turn's next request is.
type look struct {
	// counted is what the line counts of it, and at where that is too much; 0: it is
	// not (compact.Line.Passed).
	counted, at int64
	// near says that it is over the line before that, where a summary is begun ahead
	// (compact.Line.Nears). Lesson 104.
	near bool
	now  inRequest
	// least is what it would have at the least, if the conversation was made short
	// first; nothing, if nobody had to know.
	least inRequest
}

// inRequest is what a request has in it.
type inRequest struct {
	items []codexapi.Item
	tools *requestTools
	size  tokencount.Size
}

func (a inRequest) parts() []Part { return partsOf(a.items, a.tools, a.size) }

// full says that the window does not hold the request, whatever the line is.
func (l look) full() bool { return l.at > 0 && l.at == l.now.size.Window }

// look looks. fresh is shortening's; coming is what the turn is about to add to the
// history: what the user has said, and what the model is told before that.
func (tc *turnContext) look(m models.Info, fresh int, coming ...codexapi.Item) look {
	line := tc.cfg.AutoCompact.Line(m)
	refused := tc.short.refused != nil // then it is too big, whatever the line says (Lesson 97)
	if line == (compact.Line{}) && !refused {
		return look{}
	}
	all := tc.history.ForPrompt()
	if len(all) < fresh {
		return look{} // left behind (turnHistory.ForPrompt): it stops before the next request
	}
	items := slices.Concat(all, coming, tc.waiting())
	r := tc.tools(items)
	last, then := tc.last.get()
	l := look{now: inRequest{items, r, last.size(then, items, r, m.UsableContextWindow())}}
	total := l.now.size.Total()
	l.counted, l.at = line.Passed(total, last.first)
	l.near = line.Nears(total, last.first)
	if l.at == 0 && !refused {
		return l
	}
	l.least = tc.least(m, all[:len(all)-fresh], fresh > 0 || len(coming) > 0)
	if refused {
		if l.at == 0 {
			l.counted, l.at = total, total
		}
		return l
	}
	if above := line.Above(max(l.least.size.Total(), tc.short.stays)); above != line {
		if !tc.short.warned {
			tc.short.warned = true
			tc.warn("the conversation is to be made short at %d tokens, but about %d are there in any case (%s): what comes after those is counted",
				line.At, l.least.size.Total(), partsText(l.least.parts()))
		}
		l.counted, l.at = above.Passed(total, last.first)
	}
	return l
}

func (tc *turnContext) warn(format string, args ...any) {
	tc.emit(TurnEvent{engine.Warning{Message: fmt.Sprintf(format, args...)}})
}

// least is what the turn's next request would have in it if old, the conversation, was
// made short first, and the summary was as long as the last one: what no summary takes
// the place of. opening: the user has said something after that.
func (tc *turnContext) least(m models.Info, old []codexapi.Item, opening bool) (a inRequest) {
	short := tc.shortOf(tc.asRead(old), nil, standIn{}, m, tc.dropped).Items
	if i := compact.Summarized(old); i >= 0 {
		short[compact.Last(short)] = old[i]
	}
	if opening {
		short = tc.withOpening(short)
	}
	tc.afresh(func() {
		a.items = slices.Concat(short, tc.catchUp(short), tc.waiting())
		a.tools = tc.tools(a.items)
	})
	a.size = lastTurn{}.size(0, a.items, a.tools, m.UsableContextWindow())
	return a
}

// waiting is what came in while the turn ran, as the history will have it; it goes
// on waiting.
func (tc *turnContext) waiting() []codexapi.Item {
	us := tc.pending.waitingNow()
	if len(us) == 0 {
		return nil
	}
	items := tc.history.ForPrompt()
	return withCalls(allAfter(us, items, tc.cfg.UntrustedAsMessages, func(string) {}), items, tc.cfg.UntrustedAsMessages)
}

// makeRoom makes the conversation short, if the turn's next request would be too
// long. how is as it is by then (makeShort). With an error, the turn does not go on.
//
// What the user said to start the turn is recorded before, not after as in Codex
// (how.fresh). So what is measured is what will be sent, all of it: what the model
// is told of how things are, what the program brought, what was pasted. Codex
// measured the conversation without it, and started a turn 1,000 tokens under the
// line that had 60,000 pasted into it (a TODO in core/src/session/turn.rs; since
// pull request 68618, December 2026, it adds the user's words, but not what else it
// will tell the model). And nothing has to be saved if it goes wrong: not when the
// summary fails, not when the user stops it, not when the process dies.
//
// It ends, whatever the server answers. Made short, and still over the line, the
// conversation is sent as it is, as long as the window holds it: to do it again
// would change nothing. So it is if there is nothing to make shorter. If the window
// does not hold it, or if it is too long again one reply later, and that refills times
// in a row, the turn stops, and says what takes the room.
func (tc *turnContext) makeRoom(ctx context.Context, how *shortening) error {
	for s := &tc.short; ; {
		if done, err := tc.startAnew(ctx, how); err != nil { // Lesson 107
			return err
		} else if done {
			continue // what the user said, all of it, may be too long still
		}
		m := tc.cfg.model() // each time: its window may turn out to be smaller (Lesson 97)
		l := tc.look(m, how.fresh+how.since)
		if _, un := tc.unopened(m); un { // Lesson 103: whatever the line says
			if tc.cfg.AutoCompact.Off {
				no := tc.stuck(m)
				no.Off = true
				return no
			}
			if err := tc.giveWay(ctx, m, how, l, engine.Sealed); err != nil {
				return err
			}
			continue
		}
		if l.near || l.at > 0 || tc.coldAhead(m) { // Lessons 104 and 105
			switch done, err := tc.fromAhead(ctx, m, how, l, l.at > 0); {
			case err != nil:
				return err
			case done:
				tc.goOnAhead(m, how)
				continue
			}
		}
		if tc.shortenOld(ctx, m, l) { // Lesson 101
			continue // it may be enough
		}
		if l.at == 0 {
			return nil
		}
		asShort := s.tried && s.replies == 0 // as it gets
		switch least := l.least.size.Total(); {
		case s.refused != nil && (asShort || least >= l.now.size.Total()):
			return s.refused.stop(l.now.parts())
		case l.full() && asShort:
			return tc.noRoom(m, l.now, l.at, 0)
		case l.full() && least >= l.at:
			return tc.noRoom(m, l.least, l.at, 0)
		case asShort, least >= l.now.size.Total():
			return nil
		}
		if s.tried && s.replies == 1 {
			s.inVain++
		} else {
			s.inVain = 0
		}
		if s.inVain == refills {
			return tc.noRoom(m, l.now, l.at, refills)
		}
		if err := tc.giveWay(ctx, m, how, l, tc.handover(m, l.now.size.Total(), true)); err != nil {
			return err
		}
	}
}

// giveWay has the conversation made short, for l, a look at it, is too much for m, the
// turn's model; by the one that answered last, if why says so. With an error, the turn does
// not go on.
func (tc *turnContext) giveWay(ctx context.Context, m models.Info, how *shortening, l look, why engine.Handover) error {
	s := &tc.short
	was := engine.Compacting{Phase: how.phase, Size: l.now.size, Counted: l.counted, Line: l.at, Why: why}
	if s.refused != nil {
		was.Refused = s.refused.err
	}
	ws, err := tc.writers(m, how, why)
	if err != nil {
		return err
	}
	tc.byWhom(&was, ws[0], how)
	if was.By != "" && s.refused != nil {
		s.unproven = s.refused
	}
	tc.emit(TurnEvent{was})
	err = tc.sumUp(ctx, how, why, ws)
	// If the turn's model refuses that, too, it is its turn: it goes down step by step
	// till one is taken (squeeze), which the one before had no reason to.
	s.tried = s.refused == nil || was.By == "" || tc.absent.has(was.By)
	s.refused, s.replies = nil, 0
	if errors.Is(err, ErrNotShorter) {
		s.stays, s.warned = l.now.size.Total(), true
		tc.warn("%v. It goes on, over the line", fmt.Errorf(notCompacted, err))
	} else if _, un := tc.unopened(m); err != nil && un && why != engine.Sealed && ctx.Err() == nil {
		return nil // so it turned out, and is made again, of what was said (Lesson 103)
	} else if err != nil {
		return fmt.Errorf(notCompacted, err)
	} else {
		tc.goOnShort(m)
	}
	if n := tc.tellNow(); how.fresh > 0 {
		how.fresh += n
	}
	return nil
}

// goOnAhead is what giveWay does once the conversation is short, for one that was made short
// ahead. As far as the turn knows, nothing was made short in it: if the server finds it too
// long even so, there is a summary to be written still, of all of it. Lesson 104.
func (tc *turnContext) goOnAhead(m models.Info, how *shortening) {
	s := &tc.short
	s.tried, s.replies, s.inVain, s.refused = false, 0, 0, nil
	tc.goOnShort(m)
	if n := tc.tellNow(); how.fresh > 0 {
		how.fresh += n
	}
}

// byWhom puts into ev who writes the summary, if it is not the turn's model, what of, and, if
// that is why, what the turn's cannot open.
func (tc *turnContext) byWhom(ev *engine.Compacting, w writer, how *shortening) {
	if w.by != tc {
		ev.By = w.model
	}
	if ev.Why != engine.Sealed {
		return
	}
	if ev.From = w.of.source(); w.of != nil {
		said, _ := w.of.upTo(how.fresh > 0) // it is there: a writer has it
		ev.Reads = tokencount.Items(withoutThoughts(said))
	}
	made := tc.last.madeBy()
	ev.Unopened = &engine.Unopened{SealedFor: engine.SealedFor{Model: made.Model, CompHash: made.CompHash}, Provider: made.Provider, Said: tc.unread.sealedFor(tc.cfg.model().Slug)}
	for _, it := range tc.history.ForPrompt() {
		if it.IsSealed() {
			ev.Unopened.Chars = len(it.EncryptedContent)
		}
	}
	if ev.Size.Total() == 0 { // there is no line, and nobody looked
		ev.Size = tc.size(tc.cfg.model(), nil)
	}
}

// goOnShort has the turn go on with a conversation that was made short: with the
// tools there are now (Lesson 67), and not with those it started with, for nothing
// it has asked with them is in the conversation any more; and with a model that
// knows nothing but what the summary says, and that says nothing of how things are
// (compact.DefaultPrompt): tellNow has that.
func (tc *turnContext) goOnShort(m models.Info) {
	if now := tc.inForce(); now.toolsets != tc.cfg.toolsets {
		tc.cfg.Engine.SetToolset(now.Engine.Toolset())
		tc.cfg.toolsets = now.toolsets
		tc.given = tc.cfg.Engine.Tools
	}
	tc.req = tc.cfg.requestTools(m, tc.history.ForPrompt())
}

// tellNow tells the model how things are, as far as it does not know, and returns in how
// many items. It is told before what came in meanwhile: those are the last words, and the
// user's.
func (tc *turnContext) tellNow() int {
	now := tc.catchUp(tc.history.ForPrompt())
	tc.history.Record(now...)
	for _, it := range now {
		tc.emit(TurnEvent{engine.InputRecorded{Item: it}})
	}
	return len(now)
}

// tidyUp makes the conversation short once the turn has its answer, res, and nobody has
// said anything more, if it is over the line for that (compact.When.AfterTurn). The
// next turn need not wait for it then. It returns how many requests the turn has sent
// by then.
//
// The answer stands, whatever comes of this. A summary that fails is a warning, and
// the next turn finds the conversation as it was. Stopped, the turn is not aborted: it
// was done (stopTidying). That is, unless the user has said something meanwhile: then
// it was to go on for that (activeTurn.tidying).
func (tc *turnContext) tidyUp(ctx context.Context, res engine.Result) (sent int) {
	m := tc.cfg.model()
	line := tc.cfg.AutoCompact.Line(m)
	if line.AfterTurn <= 0 || ctx.Err() != nil || len(tc.pending.waitingNow()) > 0 {
		return res.Requests
	}
	size := tc.size(m, nil)
	last, _ := tc.last.get()
	counted, at := line.PassedAfterTurn(size.Total(), last.first)
	if at == 0 || tc.least(m, tc.history.ForPrompt(), false).size.Total() >= at {
		return res.Requests
	}
	tc.answered(&res)
	how := shortening{phase: engine.AfterTurn, sent: res.Requests}
	l := look{now: inRequest{size: size}, counted: counted, at: at}
	if done, err := tc.fromAhead(ctx, m, &how, l, true); done || err != nil { // Lesson 104
		return res.Requests
	}
	tc.emit(TurnEvent{engine.Compacting{Phase: engine.AfterTurn, Size: size, Counted: counted, Line: at}})
	if err := tc.makeShort(ctx, &how); err != nil && ctx.Err() == nil {
		tc.warn("%v", fmt.Errorf(notCompacted, err))
	}
	return how.sent
}

// tidying is the result of a turn that is done, but for making the conversation short
// for the next (tidyUp); nil: it is at work, or will be, for something waits that came
// in meanwhile, and nobody has answered that.
//
// It looks at what waits first. The turn takes it only once it says that it is at work
// again (admitAndRun): the other way round, it could do both between the two looks, and
// what the user said would pass for answered. The loop calls this, and what the user
// says comes through the loop: none of it comes in after the look.
func (a *activeTurn) tidying() *engine.Result {
	if len(a.pending.waitingNow()) > 0 {
		return nil
	}
	return a.answered.Load()
}

// stopTidying stops turn a, which is only making the conversation short: that stays as
// it was, or is short already. The turn ends as it would have, with its answer, res.
func (s *Session) stopTidying(a *activeTurn, res engine.Result) {
	a.cancel()
	if !a.reported {
		if r, ok := s.waitTurn(a.id, interruptGrace); ok {
			res.Requests = r.res.Requests
		}
	}
	a.permit.revoke()
	s.finishTurn(turnResult{id: a.id, res: res})
}

// noRoom is the error for a request with what a says it has, times NoRoomError's.
func (tc *turnContext) noRoom(m models.Info, a inRequest, at int64, times int) *NoRoomError {
	return &NoRoomError{Model: m.Slug, Size: a.size, Line: at, Times: times, Parts: a.parts()}
}
