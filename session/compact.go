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
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/worldstate"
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
	if _, un := tc.unopened(tc.cfg.model()); !un && !compact.Worth(tc.history.ForPrompt()) { // Lesson 103
		return 0, ErrNothingToCompact
	}
	if w := tc.warm; w != nil { // as in a regular turn: the request goes on from it
		tc.warm = nil
		if err := w.wait(ctx, tc.cfg.prewarmWait()); err != nil {
			return 0, err
		}
		tc.last.warmed(w) // Lesson 105
	}
	m := tc.cfg.model()
	program, err := tc.cfg.Access.For(m)
	if err != nil {
		return 0, err
	}
	tc.asks = program
	// A model that cannot hold the conversation cannot sum it up: the one before
	// can (Lesson 98). That auto_compaction is off is no matter: this was asked for.
	tc.req = tc.tools(tc.history.ForPrompt()) // for the size
	tc.moved(tc.req.now)                      // Lesson 108
	size := tc.size(m, nil).Total()
	last, _ := tc.last.get()
	_, at := compact.When{Counts: tc.cfg.AutoCompact.Counts}.Line(m).Passed(size, last.first)
	how := shortening{keep: t.keep}
	if t.keep == "" && !tc.longAgo(m) { // else it says nothing of that. Lesson 104
		l := look{now: inRequest{size: tc.size(m, nil)}, counted: size, at: at}
		if done, err := tc.fromAhead(ctx, m, &how, l, true); done || err != nil {
			return 0, err
		}
	}
	for {
		why := tc.handover(m, size, at > 0)
		ws, err := tc.writers(m, &how, why)
		if err != nil {
			return how.sent, err
		}
		if why != engine.NoHandover { // else there is nothing to say: it is what the user asked for
			ev := engine.Compacting{Phase: engine.Asked, Size: tc.size(m, nil), Counted: size, Line: at, Why: why}
			tc.byWhom(&ev, ws[0], &how)
			tc.emit(TurnEvent{ev})
		}
		err = tc.sumUp(ctx, &how, why, ws)
		if _, un := tc.unopened(m); err == nil || !un || why == engine.Sealed || ctx.Err() != nil {
			return how.sent, err
		} // so it turned out, and it is made again, of what was said (Lesson 103)
	}
}

// shortening is one time a conversation is made short.
type shortening struct {
	phase engine.Phase
	keep  string // what the user wants kept above all; "": nothing in particular
	sent  int    // how many requests the turn has sent before
	// fresh is how many items at the end of the history are what the user has
	// said just now, and what the model has to be told before that: the turn put
	// them there, and nobody has answered. They are not summed up. They stay,
	// after the summary, told as to one who knows only that. Lesson 96.
	fresh int
	// since is how many items after those came in before the model was asked: they stay
	// as they are. Lesson 97.
	since int
	// by is who is asked, if not the turn's model: the turn as it would be on the one that
	// answered last. Lesson 98.
	by *turnContext
	// longer: the short conversation takes the place of the long one even if it is no
	// shorter. There is a part in that which the turn's model cannot read (engine.Sealed).
	longer bool
	// from is what is summed up, if not the conversation as the session has it. Lesson 103.
	from *original
	// saves is by how many tokens the short conversation has to be shorter, or it is of no use;
	// 0: by any. Lesson 104.
	saves int64
	// notes are asked for, if not nil, and nothing takes the place of anything: what came is
	// in wrote. Lesson 109.
	notes *compact.Notes
	wrote string
}

// makeShort asks the model for a summary, or the server to make the conversation short
// itself (Lesson 102), and puts that in the place of all that was said. how is as it is by
// then: how many requests the turn has sent, and how much of the history is what the user
// has just said. An error: the conversation is what it was, item for item.
//
// Two may be at work here (Lesson 98). by is who writes the summary: the request is all
// its own, its name, its tools, its window, for it is to be the next one the server had
// from it. tc is who goes on with it: the conversation is made for that.
//
// And it need not be the session's conversation that is summed up (Lesson 103). how.from is
// the same as it was before the server made something of it: read whole, by one who has not
// read it yet, or no more. What comes of it takes the place of the session's all the same.
func (tc *turnContext) makeShort(ctx context.Context, how *shortening) error {
	by := how.by
	if by == nil {
		by = tc
	}
	defer by.tellWindow() // Lesson 97
	m := by.cfg.model()
	items, read := tc.history.ForPrompt(), by.history.ForPrompt()
	if ctx.Err() != nil {
		return context.Cause(ctx) // left behind, maybe, and nothing was read (turnHistory.ForPrompt)
	}
	tc.req = tc.tools(items)
	end := len(items) - how.fresh - how.since
	old, dropped := items[:end], tc.dropped
	var asked tokencount.Size
	if o := how.from; o == nil {
		read = read[:end]
		old = tc.asRead(old)
		by.req = by.tools(read)
		asked = by.sizeOf(m, read)
	} else { // Lesson 103
		var err error
		if old, err = o.upTo(how.fresh > 0); err != nil {
			return err
		}
		read, dropped = readBy(by, old), o.dropped
		defer func(was *requestTools) { tc.req = was }(tc.req) // what the request has is not what the turn's has
		by.req = by.cfg.requestTools(m, read)
		asked = lastTurn{}.size(0, read, by.req, m.UsableContextWindow())
	}
	cfg, input := by.summaryRequest(read)
	cfg.AccessProgram = by.asks
	ask, purpose := compact.Request{Prompt: tc.cfg.CompactPrompt, Keep: how.keep, Notes: how.notes}, spend.Compact
	if how.notes != nil {
		purpose = spend.Handoff
	}
	sq := newSqueeze(m, input, by.req.beside(), ask, asked) // Lesson 97
	if r := tc.short.refused; r != nil && by == tc && how.from == nil {
		sq.after(r)
	}
	cfg.Billed = func(b engine.Bill) { tc.billed(purpose, b, sq.size) }
	cfg.Notify = func(ev engine.Event) {
		if e, ok := ev.(engine.RequestSent); ok {
			e.Context = sq.size
			ev = e
		}
		tc.emit(TurnEvent{ev})
	}
	var in standIn
	var err error
	var asks bool
	var why error
	if how.notes == nil {
		asks, why = tc.serverMay(by, how, sq) // Lesson 102
	}
	if asks {
		in.sealed, why = tc.serverMakes(ctx, cfg, how, input)
	}
	if why != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if asks && tc.notOpened(cfg.ModelName, input, why) == thoughtsUnread { // Lesson 103
			return tc.makeShort(ctx, how) // without them
		}
		never := errors.Is(why, errNotAll)
		if asks {
			var yes bool
			if yes, never = instead(why); !yes {
				return why
			}
			if never {
				tc.unsealed.add(cfg.ModelName)
			}
			sq.shorter(why)
			asks = false
		}
		tc.emit(TurnEvent{engine.NotByServer{N: how.sent, Err: why, Never: never}})
	}
	if !asks {
		if in.summary, err = tc.modelWrites(ctx, cfg, how, input, ask, sq); err != nil {
			if ctx.Err() == nil && tc.notOpened(cfg.ModelName, input, err) == thoughtsUnread { // Lesson 103
				return tc.makeShort(ctx, how) // without them
			}
			return err
		}
	}
	if n, long := sq.tooMuch(); n > 0 {
		tc.cfg.windows.refused(cfg.ModelName, n, long)
	}
	if how.notes != nil { // Lesson 109: the conversation stays as it is
		how.wrote = in.summary
		return nil
	}
	done := engine.Compacted{Phase: how.phase, Of: how.from.source()}
	if in.sealed != nil {
		done.Sealed = &engine.SealedFor{Model: cfg.ModelName, CompHash: m.CompHash}
	}
	return tc.putIn(ctx, how, items, old, nil, in, dropped, done)
}

// putIn puts in in the place of old, what was said, and the conversation that comes of it in
// the place of items, all there is: for the turn to go on with. came is what stays as it is,
// between that and what the user has said just now (Lesson 104). done is what the client is to
// hear, as far as it is known by then. An error: the conversation is what it was.
//
// All that has to be true of the moment is asked here, and not when the summary was written:
// what the model has going, what there is to be found again, what it is to be told.
func (tc *turnContext) putIn(ctx context.Context, how *shortening, items, old, came []codexapi.Item, in standIn, dropped int, done engine.Compacted) error {
	before := tc.sizeOf(tc.cfg.model(), items)
	short := tc.shortOf(old, came, in, tc.cfg.model(), dropped)
	brought := len(hostcontext.InForce(short.Items)) // before the turn brings more
	short.Items = follows(short.Items, came, tc.cfg.UntrustedAsMessages)
	fresh := how.fresh
	if fresh > 0 {
		all := tc.withOpening(short.Items)
		fresh = len(all) - len(short.Items) // it is told more, or less, than it was in the long one
		short.Items = append(all, withCalls(items[len(items)-how.since:], all, tc.cfg.UntrustedAsMessages)...)
	}
	after := tc.sizeAfter(tc.cfg.pictures(fixed(short.Items), tc.cfg.model()).ForPrompt())
	if after.Total() >= before.Total() && !how.longer {
		return ErrNotShorter
	}
	if how.saves > 0 && before.Total()-after.Total() < how.saves { // Lesson 104
		return errSavesLittle
	}
	done.Summary, done.Said, done.Left = in.summary, short.Said, short.Left
	done.Going, done.Still = goingOn(short.started, short.Items), short.still(brought, hostcontext.Lost(items, short.Items))
	done.Before, done.After = before, after
	if in.sealed != nil {
		done.Sealed.Chars = len(in.sealed.EncryptedContent)
	}
	if done.New != nil { // Lesson 107
		done.New.Answers, done.New.Calls = short.Answers, callsIn(items)-callsIn(short.Items)
	}
	if ctx.Err() != nil || !tc.replace(short.Short, done, tc.contextLine(tc.asks)) {
		return context.Cause(ctx)
	}
	how.fresh = fresh
	return nil
}

// modelWrites asks the model for a summary, till there is one, or it is no use. cfg and input
// are the request's, but for ask, and sq has it fit.
func (tc *turnContext) modelWrites(ctx context.Context, cfg engine.Config, how *shortening, input []codexapi.Item, ask compact.Request, sq *squeeze) (string, error) {
	var none *compact.NoSummary
	for try := 1; ; try++ {
		fitted, err := sq.fit()
		if err != nil {
			return "", err
		}
		if ask.Left = sq.left; sq.news {
			tc.emit(TurnEvent{engine.SummaryCut{Left: sq.left, Size: sq.size.Total(), Room: sq.room, Refused: sq.err}})
		}
		var reply *codexapi.Response
		reply, how.sent, err = engine.Ask(ctx, cfg, how.sent, append(fitted[:len(fitted):len(fitted)], ask.Message(none)))
		if err != nil {
			if sq.shorter(err) {
				try-- // it was no reply
				continue
			}
			return "", sq.failed(err)
		}
		var summary string
		if summary, none = ask.Summary(reply); none == nil {
			return summary, nil
		}
		tc.emit(TurnEvent{engine.NoSummary{N: how.sent, Why: none.Why, Again: try < summaryTries}})
		if try == summaryTries {
			return "", none
		}
	}
}

// madeShort is a short conversation, and what it says of itself.
type madeShort struct {
	compact.Short
	started worldstate.Started
	had     worldstate.Had
	found   []string // the tools the model has as tool_search gave them
}

// shortOf is the conversation that takes the place of old, for m to go on with: the
// summary, or what the server made (Lesson 102), what the model has going (Lesson 99), and
// what it had, and can have again (Lesson 100). The last two are the same whoever made it
// short: with what the server had made alone, gpt-6-luna did not call a tool it had found,
// 2 times of 2, and looked for a file it had saved with find.
//
// old has the pictures in it that m does not take (asRead); dropped is how many of the user's
// messages are not in it any more. came is what goes after all of it, as it is (Lesson 104).
func (tc *turnContext) shortOf(old, came []codexapi.Item, in standIn, m models.Info, dropped int) madeShort {
	if in.anew != nil { // Lesson 107: before what the model is told of its new window
		came = in.anew.came
	}
	short := madeShort{started: begunIn(came, tc.started())}
	switch from, first := tc.asGoesOn(m, old), tc.startsWith(old); {
	case in.anew != nil:
		short.Short = compact.StartAnew(from, came, first, tc.keeps(m), dropped, in.anew.byUser)
	case in.sealed != nil:
		short.Short = compact.ReplaceSealed(from, first, *in.sealed, tc.keeps(m), dropped)
	default:
		short.Short = compact.Replace(from, first, in.summary, tc.keeps(m), dropped)
	}
	short.had = tc.had(old, short.Items)
	if in.anew != nil {
		short.started.Before, short.had.Before = worldstate.ThisWindow, worldstate.ThisWindow
	}
	short.found, short.had.Tools = tc.hadTools(m, old, short.Items)
	short.Items = slices.Concat(short.Items, tc.tellStarted(short.started), tc.tellHad(short.had))
	return short
}

// summaryRequest is the request that asks for the summary, but for what asks for
// it: the next one of the conversation, down to the tools, which it may not call.
// Were it another, the server would read all of it anew, at the price of new
// input, just when there is most of it. Of 7,101 tokens OpenAI's had 6,727 in its
// cache this way, all that was sent before; with the tools taken out, as for a
// request that may call none, not one. tool_choice is no part of what it compares.
//
// In a turn it is the next one of the turn: the tools are those of the request
// before, whatever has become of them since (Lesson 67). items is the conversation
// up to where the summary is to go.
func (tc *turnContext) summaryRequest(items []codexapi.Item) (engine.Config, []codexapi.Item) {
	m := tc.cfg.model()
	cfg, _, _ := tc.cfg.requests(m)
	r := tc.tools(items)
	cfg.Tools, cfg.Declared = r.now, r.declared
	h := tc.cfg.thoughts(fixed(items), tc.unread) // Lesson 103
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
	return cfg, forTools{History: h, req: r}.ForPrompt()
}

// fixed is a conversation nobody adds to.
type fixed []codexapi.Item

func (f fixed) Record(...codexapi.Item)    {}
func (f fixed) ForPrompt() []codexapi.Item { return slices.Clone(f) }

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
func (tc *turnContext) sizeAfter(items []codexapi.Item) (n tokencount.Size) {
	tc.afresh(func() {
		n = lastTurn{}.size(0, slices.Concat(items, tc.catchUp(items)), tc.tools(items), tc.cfg.model().UsableContextWindow())
	})
	return n
}

// withOpening is items and what the user said to start the turn, with what the model
// has to be told before that, if items are all it knows. Lesson 96.
func (tc *turnContext) withOpening(items []codexapi.Item) (all []codexapi.Item) {
	tc.afresh(func() {
		now, said := tc.opening(items, func(string) {}) // that it was cut was said before
		all = slices.Concat(items, now, said)
	})
	return all
}

// afresh has f find the tools as a conversation made short has them: told from
// there on, and not as they were in the turn's last request.
func (tc *turnContext) afresh(f func()) {
	req := tc.req
	tc.req = nil
	f()
	tc.req = req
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
	s.last, s.lastTools, s.lastRead = lastTurn{by: tc.answerer(tc.cfg.model())}, 0, lastRead{}
	s.pin.pinned(Pinned{})
	line := rollout.Replaced(ev.Summary, short.Items, s.window, s.dropped)
	s.sealedBy = nil
	s.unread.short()
	if d := s.ahead.drop(); d != nil && ev.Ahead == nil { // Lesson 104: what it is of is gone
		gone := engine.AheadDropped{Err: errOvertaken, Overtaken: true}
		if d.over() {
			gone.Took, gone.Written = d.took, d.err == nil
		}
		s.deliver(Event{ID: tc.id, Msg: TurnEvent{gone}})
	}
	if by := ev.Sealed; by != nil { // Lesson 102
		s.sealedBy = &rollout.SealedBy{Model: by.Model, CompHash: by.CompHash, Provider: tc.cfg.provider()} // Lesson 103
		line = rollout.ReplacedBySealed(*s.sealedBy, short.Items, s.window, s.dropped)
	}
	if by := ev.New; by != nil { // Lesson 107
		line = rollout.StartedAnew(by.ByUser, short.Items, s.window, s.dropped)
	}
	s.persist(line, settings)
	s.deliver(Event{ID: tc.id, Msg: TurnEvent{ev}})
}
