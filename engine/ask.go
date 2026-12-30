package engine

import (
	"context"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 95: a request that is not part of the conversation. kcodex has
// something to ask the model itself, a summary of all that was said, and the
// reply is for kcodex to read. RunTurn cannot do it: it records what comes back,
// and runs the calls in it. Codex has its compaction read the stream with a loop
// of its own (drain_to_completed in core/src/compact.rs), and records the reply
// in the history all the same, to find the text in it there.

// Ask sends input as one request, made as those of a turn of cfg are, and
// returns the reply once it is whole. It goes the way they go: sent again as
// cfg.Retry says, over the Model's other way once that is used up, with a
// RequestSent for each and a Bill for each. But nothing is recorded, no call in
// the reply is run, and there is no ReplyReceived: what the reply is good for,
// the caller has to say.
//
// The requests are numbered from after+1 on; sent is the number of the last. A
// caller that asks a second time goes on from there.
//
// It returns the reply or an error, never both, and never a part of a reply: one
// cut off, stopped by the server's limit or by a filter is an error, as it is in
// a turn. ctx stops it, a wait too.
func Ask(ctx context.Context, cfg Config, after int, input []codexapi.Item) (reply *codexapi.Response, sent int, err error) {
	if err := cfg.ToolChoice.Check(cfg.Tools); err != nil {
		return nil, after, err
	}
	cfg.Process, cfg.readOnly = AfterComplete, true
	cfg.Pending, cfg.Preempt, cfg.Retool, cfg.Remind, cfg.Watch, cfg.Pause = nil, nil, nil, nil, nil, nil
	cfg.turnState, cfg.notes = &codexapi.TurnState{}, &turnNotes{}
	if cfg.Floor == nil {
		cfg.Floor = NewFloor() // nobody will be on it
	}
	sent = after
	var t tries
	for {
		if err := ctx.Err(); err != nil {
			return nil, sent, err
		}
		sent++
		cfg.notify(cfg.requestSent(sent, input))
		reply, _, err := sample(ctx, cfg, nothing{}, sent, input)
		if err == nil {
			return reply, sent, nil
		}
		if ctx.Err() != nil {
			return nil, sent, err
		}
		ev, at, ok := t.next(cfg.Retry, err)
		if ok {
			ev.N = sent
			cfg.notify(ev)
		} else if at, ok = fallBack(cfg, err); ok {
			cfg.notify(FellBack{N: sent, Err: err})
			t = tries{}
		} else {
			return nil, sent, err
		}
		if waitUntil(ctx, nil, at) == stopped {
			return nil, sent, ctx.Err()
		}
	}
}

// nothing is the history of who has none: what is recorded there is gone.
type nothing struct{}

func (nothing) Record(...codexapi.Item)    {}
func (nothing) ForPrompt() []codexapi.Item { return nil }
