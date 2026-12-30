package session

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 95: the conversation is made short (package compact). It is a turn of
// its own, the third kind of task: it asks the model for a summary, and puts
// that in the place of all that was said.
//
// One rule stands above the rest here: until there is a summary, whole and fit
// to go on from, nothing is touched. A reply with nothing in it, one cut off, a
// filter, no network, the user pressing Esc, the process dying: after each the
// conversation is what it was, item for item. It can only be lost once.

const kindCompact taskKind = "compact"

// summaryTries is how many replies without a summary are put up with. Each costs
// the reading of the whole conversation, from the cache if all is well. What the
// network does in between is Retry's business, and does not count.
const summaryTries = 3

// ErrNothingToCompact: nothing was said that a summary could take the place of,
// at all or since the last one. The model was not asked.
var ErrNothingToCompact = errors.New("nothing was said yet that a summary could take the place of")

// ErrNotShorter: with the summary, the conversation would be no shorter than it
// is.
var ErrNotShorter = errors.New("with the summary it would be no shorter")

// notCompacted is how the error of a turn starts that was to make the
// conversation short, and did not.
const notCompacted = "the conversation was not compacted, and is as it was: %w"

// StartCompact starts a turn that makes the conversation short, if none is
// running, and answers as StartTurn does. keep is what the user wants kept above
// all, in their words, "" for nothing in particular. engine.Compacted says that it
// is done, and what the summary is; a TurnComplete with an error, that it is not,
// and the conversation is as it was.
//
// With a turn running it is NotIdle, and nothing happens: what the model is in the
// middle of is what a summary is worst at. Codex's core stops the turn, and starts
// this one in its place; its TUI, though, does not take /compact while a task runs.
// Whoever wants that can say so: Interrupt, then this.
func (s *Session) StartCompact(ctx context.Context, keep string) (TurnStart, error) {
	return s.submitInputAs(ctx, s.nextID(), &turnInput{mode: ifIdle, task: compactTask{keep: keep}})
}

type compactTask struct{ keep string }

func (compactTask) kind() taskKind { return kindCompact }

func (t compactTask) run(ctx context.Context, tc *turnContext, _ string) (engine.Result, error) {
	n, err := t.compact(ctx, tc)
	if err != nil {
		err = fmt.Errorf(notCompacted, err)
	}
	return engine.Result{Requests: n}, err
}

// compact returns how many requests it sent.
func (t compactTask) compact(ctx context.Context, tc *turnContext) (sent int, _ error) {
	if !compact.Worth(tc.history.ForPrompt()) {
		return 0, ErrNothingToCompact
	}
	if w := tc.warm; w != nil { // as in a regular turn: the request goes on from it
		tc.warm = nil
		if err := w.wait(ctx, tc.cfg.prewarmWait()); err != nil {
			return 0, err
		}
	}
	m := tc.cfg.model()
	program, err := tc.cfg.Access.For(m)
	if err != nil {
		return 0, err
	}
	cfg, input := tc.summaryRequest()
	cfg.AccessProgram = program
	// A model that cannot hold the conversation cannot sum it up: the one before
	// can (Lesson 35).
	if tc.cfg.Lookup != nil {
		if err := tc.fits(m, nil); err != nil {
			return 0, err
		}
	}
	before := tc.size(m, nil)
	cfg.Billed = func(b engine.Bill) { tc.billed(spend.Compact, b, before) }
	cfg.Notify = func(ev engine.Event) {
		if e, ok := ev.(engine.RequestSent); ok {
			e.Context = before
			ev = e
		}
		tc.emit(TurnEvent{ev})
	}
	ask := compact.Request{Prompt: tc.cfg.CompactPrompt, Keep: t.keep}
	var summary string
	var none *compact.NoSummary
	for try := 1; ; try++ {
		var reply *codexapi.Response
		reply, sent, err = engine.Ask(ctx, cfg, sent, append(input[:len(input):len(input)], ask.Message(none)))
		if err != nil {
			return sent, err
		}
		if summary, none = ask.Summary(reply); none == nil {
			break
		}
		tc.emit(TurnEvent{engine.NoSummary{N: sent, Why: none.Why, Again: try < summaryTries}})
		if try == summaryTries {
			return sent, none
		}
	}
	items := tc.history.ForPrompt()
	short := compact.Replace(items, tc.startsWith(items), summary, compact.Room(m.UsableContextWindow()), tc.dropped)
	after := tc.sizeAfter(short.Items)
	if after.Total() >= before.Total() {
		return sent, ErrNotShorter
	}
	done := engine.Compacted{Summary: summary, Said: short.Said, Left: short.Left, Before: before, After: after}
	if ctx.Err() != nil || !tc.replace(short, done, tc.contextLine(program)) {
		return sent, context.Cause(ctx)
	}
	return sent, nil
}

// summaryRequest is the request that asks for the summary, but for what asks for
// it: the next one of the conversation, down to the tools, which it may not call.
// Were it another, the server would read all of it anew, at the price of new
// input, just when there is most of it. Of 7,101 tokens OpenAI's had 6,727 in its
// cache this way, all that was sent before; with the tools taken out, as for a
// request that may call none, not one. tool_choice is no part of what it compares.
func (tc *turnContext) summaryRequest() (engine.Config, []codexapi.Item) {
	m := tc.cfg.model()
	cfg, b, _ := tc.cfg.requests(m)
	cfg.Declared = tc.cfg.declares(tc.history.ForPrompt(), cfg.ResponsesLite)
	tc.req = &requestTools{now: cfg.Tools, later: b.later, declared: cfg.Declared, whole: !tc.cfg.IncrementalExecTools}
	h := tc.history
	if tc.cfg.Lookup != nil {
		if r := cfg.Reasoning; r != nil {
			r.Effort = tc.pin.now(m, r.Effort)
		}
		h = updatesView{History: h, reads: m.SupportsReasoningEffortUpdates}
	}
	if len(cfg.Tools) > 0 {
		cfg.ToolChoice = &codexapi.ToolChoice{Mode: codexapi.ToolChoiceNone}
	} else {
		cfg.ToolChoice = nil
	}
	cfg.Meta = tc.metadata()
	cfg.Meta.Kind = model.KindCompaction
	return cfg, forTools{History: h, req: tc.req}.ForPrompt()
}

// startsWith are the instructions the short conversation starts with: those the
// model goes by now, so that it need not be told that they are others than it
// had (Lesson 84); if nobody knows, those items start with.
func (tc *turnContext) startsWith(items []codexapi.Item) string {
	if now := tc.cfg.InstructionsNow; now != nil {
		return now(&tc.cfg, tc.cfg.model())
	}
	return fragment.Began(items)
}

// sizeAfter is about how big the next request is once items are the conversation:
// with all that the turn will tell the model anew before the user's words.
func (tc *turnContext) sizeAfter(items []codexapi.Item) tokencount.Size {
	tc.req = nil // the tools as they are told then
	r := tc.tools(items)
	return lastTurn{}.size(0, slices.Concat(items, tc.catchUp(items)), r, tc.cfg.model().UsableContextWindow())
}

// replace makes short the conversation, for turn tc, whose permit is held: in
// memory, in the file, and for the client, in that order, and nothing in between.
// The turn's settings go to the file with it, and not as it starts: whoever goes
// on from the file takes them for those the conversation was last answered with.
//
// What was known of the old one goes with it. How many tokens the last reply
// counted: with that number the window would be as full as before. The effort that
// was pinned so that the start of the requests stays the same (Lesson 24): the
// start is another now.
func (s *Session) replace(tc *turnContext, short compact.Short, ev engine.Compacted, settings rollout.Item) {
	s.history.Replace(short.Items...)
	s.window, s.dropped = s.window+1, short.Left
	s.last, s.lastTools = lastTurn{model: tc.cfg.Engine.ModelName}, 0
	s.pin.pinned(Pinned{})
	s.persist(rollout.Replaced(ev.Summary, short.Items, s.window, s.dropped), settings)
	s.deliver(Event{ID: tc.id, Msg: TurnEvent{ev}})
}
