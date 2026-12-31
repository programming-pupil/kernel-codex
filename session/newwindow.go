package session

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 107: a new context window. The conversation gives way to next to nothing, and no
// summary is written: the model asked for that, with new_context, or the user did.
//
// It goes the way of a summary, all of it (putIn): what the model has going, what it can have
// again, how things are, the session's file, the summary that is being written on the side, the
// count of windows. What is another is in one place, compact.StartAnew.

// newWindows is what the turn's calls of new_context have to know.
type newWindows struct {
	// blank says that the request the turn is at has nothing in it that a new window would leave
	// behind. What the calls of its reply have done by now does not count: the call may be one of
	// several, and nobody has read what the others returned.
	blank atomic.Bool
	// started is how many the turn had.
	started atomic.Int32
}

// mostWindows is how many new windows one turn may have. A list of things to do, each in a
// window of its own, may well be long; past this the turn goes on in the last one, and that is
// made short like any other. Codex has no such number.
const mostWindows = 10

// Why there is no new window. The model reads this, and goes on without.
var (
	errBlank = errors.New("this context window is new: nothing has been done in it yet. Go on with what the user asks for")
	errKept  = errors.New("the conversation is not to be shortened here unless the user says so, and a new context window would do that. Go on in this one: the user can start a new one")
	errMany  = fmt.Errorf("this turn has had %d new context windows. Go on in this one", mostWindows)
)

// mayStartAnew is what new_context asks (tools.Turn.NewWindow).
//
// A window with nothing in it is not left for another. That is not only for nothing: a model that
// reads "take a new window" once more, and does, reads it once more after that. It is told that
// it is done (compact.StartAnew), and if it asks all the same, there is this.
func (tc *turnContext) mayStartAnew() error {
	switch {
	case tc.cfg.AutoCompact.Off: // Codex says "Context resets are disabled for this thread."
		return errKept
	case tc.windows.blank.Load():
		return errBlank
	case tc.windows.started.Load() >= mostWindows:
		return errMany
	}
	return nil
}

// nothingIn says whether a new window would leave nothing of items behind, or what the last one
// has left. A summary it would.
func nothingIn(items []codexapi.Item) bool {
	return !compact.Worth(items) && compact.Summarized(items) < 0
}

// asksAnew finds, in the last reply of items, a call of new_context that was not answered with an
// error: what the model noted for itself, and where that reply and its results start and end.
//
// Whether a new window was asked for, the conversation says, and nothing else. Codex sets a mark
// in the session for it, and takes it before the next request. If the turn is stopped before
// that, the mark is still there, and the next turn, about something else, has its conversation
// taken from under it (so it is in rust-v0.172.0; pull request 69151, of December 18th 2026, puts
// the mark with the turn). Here the user's stop, or whatever they say next, stands behind the
// call, and it is not the last reply any more. And a turn that was suspended there goes on with
// it, in another process.
func asksAnew(items []codexapi.Item) (note string, from, to int, ok bool) {
	to = len(items)
	for to > 0 { // the reply was cut off by the filter, after the call: that is of the old window
		if k, _ := fragment.KindOf(items[to-1]); k != fragment.ContentFilter {
			break
		}
		to--
	}
	outs := to
	for outs > 0 && items[outs-1].IsToolOutput() {
		outs--
	}
	from = outs
	for from > 0 && items[from-1].FromModel() {
		from--
	}
	for _, out := range items[outs:to] {
		for _, call := range items[from:outs] {
			if n, asks := tools.AsksForNewContext(call, out); asks {
				note, ok = n, true
			}
		}
	}
	return note, from, to, ok
}

// anew is what a new window has besides what was said: standIn's, in the place of a summary.
type anew struct {
	came   []codexapi.Item // the model's last reply, and the results: nobody has read them
	byUser bool
}

// startAnew has a new window start if the model's last reply asked for it: before the turn's
// next request, for by then all that reply had done is done. false: it did not. With an error,
// the turn does not go on.
//
// Nothing of the reply is lost with the old window. Codex records what the calls beside this one
// returned, and then drops it with the rest; the model has asked for it, and never reads it.
func (tc *turnContext) startAnew(ctx context.Context, how *shortening) (bool, error) {
	items, whole := tc.history.ForPrompt(), tc.whole.ForPrompt()
	if ctx.Err() != nil {
		return false, context.Cause(ctx) // left behind, maybe, and nothing was read (turnHistory.ForPrompt)
	}
	note, from, to, ok := asksAnew(items)
	if !ok {
		return false, nil
	}
	err := tc.putAnew(ctx, how, items, from, anew{came: since(whole[from:to])}, engine.NewWindow{Note: note})
	if err != nil {
		return false, err
	}
	tc.windows.started.Add(1)
	tc.short.stays, tc.short.warned = 0, false // that was the other one
	tc.goOnAhead(tc.cfg.model(), how)
	return true, nil
}

// putAnew puts a new window in the place of items; of those the first n are what is left behind.
func (tc *turnContext) putAnew(ctx context.Context, how *shortening, items []codexapi.Item, n int, a anew, ev engine.NewWindow) error {
	how.longer = true // it is not for being shorter
	defer func() { how.longer = false }()
	ev.ByUser = a.byUser
	return tc.putIn(ctx, how, items, tc.asRead(items[:n]), nil, standIn{anew: &a}, tc.dropped, engine.Compacted{Phase: how.phase, New: &ev})
}

// StartNewWindow starts a turn that leaves what was done in the conversation behind, and what the
// model said on the way, without a summary: the model goes on from what the user said, the
// answers they got, and what it finds on the disk. It sends no request. It answers as StartTurn
// does, and engine.Compacted, with New, says that it is done.
//
// It is not the same as another session, Codex's /new and /clear: the commands go on, and so does
// the session's file, so it can be taken back with a rollback.
func (s *Session) StartNewWindow(ctx context.Context) (TurnStart, error) {
	return s.submitInputAs(ctx, s.nextID(), &turnInput{mode: ifIdle, task: anewTask{}})
}

type anewTask struct{}

func (anewTask) kind() taskKind { return kindCompact }

func (anewTask) run(ctx context.Context, tc *turnContext, _ string) (engine.Result, error) {
	if w := tc.warm; w != nil {
		w.cancel() // it is for the conversation as it was
	}
	items := tc.history.ForPrompt()
	if ctx.Err() != nil {
		return engine.Result{}, context.Cause(ctx)
	}
	err := ErrNothingToLeave
	if !nothingIn(items) {
		tc.req = tc.tools(items) // for the size
		err = tc.putAnew(ctx, &shortening{phase: engine.Asked}, items, len(items), anew{byUser: true}, engine.NewWindow{})
	}
	return engine.Result{}, err
}

// ErrNothingToLeave: nothing was done that a new window would leave behind, at all or since the
// last one started.
var ErrNothingToLeave = errors.New("nothing was done yet that a new context window would leave behind")

// callsIn is how many calls of the model's are in items.
func callsIn(items []codexapi.Item) (n int) {
	for _, it := range items {
		if it.IsToolCall() {
			n++
		}
	}
	return n
}
