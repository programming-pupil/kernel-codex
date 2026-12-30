package session

import (
	"context"
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/engine"
)

// Lesson 96: the conversation is made short without being told to. When is one
// question, and has one answer (compact.Line); this is where a turn asks it: before
// its first request.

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
func (tc *turnContext) makeRoom(ctx context.Context, how shortening) (sent int, _ error) {
	m := tc.cfg.model()
	last, _ := tc.last.get()
	size := tc.size(m, nil)
	counted, at := tc.cfg.AutoCompact.Line(m).Passed(size.Total(), last.first)
	if at == 0 {
		return how.sent, nil
	}
	tc.emit(TurnEvent{engine.Compacting{Phase: how.phase, Size: size, Counted: counted, Line: at}})
	sent, err := tc.makeShort(ctx, how)
	if err != nil && !errors.Is(err, ErrNotShorter) && !errors.Is(err, ErrNothingToCompact) {
		return sent, fmt.Errorf(notCompacted, err)
	}
	return sent, nil
}
