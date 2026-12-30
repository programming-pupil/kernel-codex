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

// shortenings are how a turn fared with making the conversation short.
type shortenings struct {
	tried   bool // it was made short in this turn, or that would not have helped
	replies int  // how many the turn got since
}

// look is a look at how big the turn's next request is.
type look struct {
	size tokencount.Size // with what waits to go with it
	// counted is what the line counts of it, and at where that is too much; 0: it is
	// not (compact.Line.Passed).
	counted, at int64
}

func (tc *turnContext) look(m models.Info) look {
	line := tc.cfg.AutoCompact.Line(m)
	if line == (compact.Line{}) {
		return look{}
	}
	items := slices.Concat(tc.history.ForPrompt(), tc.waiting())
	last, then := tc.last.get()
	l := look{size: last.size(then, items, tc.tools(items), m.UsableContextWindow())}
	l.counted, l.at = line.Passed(l.size.Total(), last.first)
	return l
}

// waiting is what came in while the turn ran, as the history will have it; it goes
// on waiting.
func (tc *turnContext) waiting() []codexapi.Item {
	us := tc.pending.waitingNow()
	if len(us) == 0 {
		return nil
	}
	items := tc.history.ForPrompt()
	return withCalls(allAfter(us, items, tc.cfg.UntrustedAsMessages, func(string) {}), items)
}

// makeRoom makes the conversation short, if the turn's next request would be too
// long. It returns how many requests the turn has sent by then: how.sent, if that
// was not needed. With an error, the turn does not go on.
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
// Made short, and still over the line, the conversation is sent as it is: to do it
// again would change nothing.
func (tc *turnContext) makeRoom(ctx context.Context, how shortening) (sent int, _ error) {
	m := tc.cfg.model()
	for s := &tc.short; ; s.tried, s.replies = true, 0 {
		l := tc.look(m)
		if l.at == 0 || s.tried && s.replies == 0 {
			return how.sent, nil
		}
		tc.emit(TurnEvent{engine.Compacting{Phase: how.phase, Size: l.size, Counted: l.counted, Line: l.at}})
		var err error
		how.sent, err = tc.makeShort(ctx, how)
		switch {
		case errors.Is(err, ErrNotShorter), errors.Is(err, ErrNothingToCompact):
		case err != nil:
			return how.sent, fmt.Errorf(notCompacted, err)
		default:
			tc.goOnShort(m)
		}
	}
}

// goOnShort has the turn go on with a conversation that was made short: with the
// tools there are now (Lesson 67), and not with those it started with, for nothing
// it has asked with them is in the conversation any more; and with a model that
// knows nothing but what the summary says, and that says nothing of how things are
// (compact.DefaultPrompt). It is told before what came in meanwhile: those are the
// last words, and the user's.
func (tc *turnContext) goOnShort(m models.Info) {
	if now := tc.inForce(); now.toolsets != tc.cfg.toolsets {
		tc.cfg.Engine.SetToolset(now.Engine.Toolset())
		tc.cfg.toolsets = now.toolsets
		tc.given = tc.cfg.Engine.Tools
	}
	items := tc.history.ForPrompt()
	tc.req = tc.cfg.requestTools(m, items)
	now := tc.catchUp(items)
	tc.history.Record(now...)
	for _, it := range now {
		tc.emit(TurnEvent{engine.InputRecorded{Item: it}})
	}
}
