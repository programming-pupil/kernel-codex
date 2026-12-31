package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 98: the user goes on with another model, and the conversation is too long for it.
// Somebody has to sum it up. The new model cannot read all of it. The one that answered last
// can, for it has: and the server has nearly all of the request in its cache, for that model
// and for no other. So it is asked once more, for the summary, and what comes of it is the
// new one's.
//
// Codex: maybe_run_previous_model_inline_compact (core/src/session/turn.rs).

// handing is what decides who sums up a conversation.
type handing struct {
	// was is the entry of the model that answered last, now that of the one the turn asks;
	// their windows as far as they are known by now (windows.on), was's family as it was
	// when it answered. was is zero if nobody has answered, or nobody knows any models.
	was, now models.Info
	// due: the conversation is to be made short before now is asked anything (more): it is
	// over now's line, or the server refused what now was sent.
	due bool
	// refused is the latter, and size is about how large that was.
	refused bool
	size    int64
	// sealed: a part of the conversation is as the server made it, for was's family.
	sealed bool
}

// why says why the model before is to sum the conversation up; NoHandover: it is not.
//
// Between now's line and its window now could do it, too: it has room for that. It would
// read all of it as new, and without what the one before was thinking on the way: the API
// leaves out the reasoning of another family.
//
// Codex has two of the three. It goes by comp_hash whatever is in the conversation: from
// gpt-5.5 to gpt-6-luna three sentences are summed up. "History produced under one
// compaction-compatible model configuration may not be safe to carry directly into another"
// (openai/codex#27520); it does not say what would go wrong. What a kcodex session has is
// text, and calls, and outputs, and every model reads those. To sum them up costs a request,
// and what the summary leaves out. So kcodex looks for what is sealed: that, nobody else can
// read.
func (h handing) why() engine.Handover {
	switch {
	case h.was.Slug == "":
		return engine.NoHandover
	case h.sealed && h.was.CompHash != "" && h.now.CompHash != "" && h.was.CompHash != h.now.CompHash:
		return engine.Sealed // whether it is due or not
	case !h.due || h.was.Slug == h.now.Slug:
		return engine.NoHandover
	case h.was.UsableContextWindow() > h.now.UsableContextWindow():
		return engine.SmallerWindow
	case h.refused && h.was.UsableContextWindow() > h.size:
		return engine.TookLess
	}
	return engine.NoHandover
}

// sealed says whether a part of items is one that only the server can read: what it made
// itself of a conversation that got long. kcodex asks for none yet; a session from
// elsewhere may have it.
func sealed(items []codexapi.Item) bool {
	return slices.ContainsFunc(items, func(it codexapi.Item) bool {
		return it.Type == "compaction" || it.Type == "context_compaction"
	})
}

// begin puts what starts the turn into the history: now, what m, the turn's model, has to be
// told, and said, what the user has said. If the conversation is too long for m, and the
// model that answered last is to sum it up, that comes first. What the user said is in the
// history and in the file by then, whatever becomes of it (Lesson 96), and the model that
// sums up does not see it: nobody has answered it.
//
// What m is to be told goes in only when the conversation is m's. The user may stop this,
// and go back to the other model: that one has no use for the instructions of one that was
// never asked (Lesson 84), and it would have to be told its own again.
func (tc *turnContext) begin(ctx context.Context, m models.Info, now, said []codexapi.Item, how *shortening) error {
	coming := slices.Concat(now, said)
	if err := tc.alone(m, tc.history.ForPrompt(), coming); err != nil {
		return err // Lesson 96: it is not recorded
	}
	l := tc.look(m, 0, coming...)
	why := tc.handover(m, l.now.size.Total(), l.at > 0)
	// Lesson 101: what tools returned long ago can go for nothing now, if m has not had the
	// conversation yet, and then it may fit. Not if the one before has to sum it up in any
	// case (engine.Sealed): that one has it in its cache, and writes the better the more it reads.
	if why != engine.Sealed && tc.shortenOld(ctx, m, l) {
		l = tc.look(m, 0, coming...)
		why = tc.handover(m, l.now.size.Total(), l.at > 0)
	}
	if tc.cfg.AutoCompact.Off {
		// Nobody makes it short unasked: if it does not fit, the turn sends nothing
		// (Lesson 35).
		if err := tc.fits(m, coming); err != nil {
			tc.history.Record(said...)
			return err
		}
	}
	least := l.least.size.Total()
	switch {
	case why == engine.NoHandover, why != engine.Sealed && least >= l.now.size.Total():
		tc.history.Record(coming...) // makeRoom has the rest
		how.fresh = len(coming)
		return nil
	case l.full() && least >= l.at: // no summary helps: the conversation stays as it is
		tc.history.Record(said...)
		return tc.noRoom(m, l.least, l.at, 0)
	}
	tc.history.Record(said...)
	how.fresh = len(said)
	return tc.giveWay(ctx, m, how, l, why)
}

// handover says why the model that answered last is to sum the conversation up, if it is,
// for the turn to go on with m. size is about how big the turn's next request is, and due
// that this is too much for m.
func (tc *turnContext) handover(m models.Info, size int64, due bool) engine.Handover {
	last, _ := tc.last.get()
	if tc.cfg.Lookup == nil || last.by.model == "" || tc.absent.has(last.by.model) {
		return engine.NoHandover
	}
	was := tc.cfg.windows.on(last.by.model, tc.cfg.Lookup(last.by.model))
	was.CompHash = last.by.compHash
	return handing{was: was, now: m, due: due, refused: tc.short.refused != nil, size: size, sealed: sealed(tc.history.ForPrompt())}.why()
}

// sumUp has the conversation made short: by the model that answered last if why says so, by
// the turn's else.
//
// If the one before cannot do it, the turn's does. That one cannot read all of it: it gets as
// much as fits (Lesson 97), which is a worse summary, and the turn goes on. Codex does the
// same only where the server makes the summary, and only with OpenAI (compact_model_fallback.
// rs): with any other provider, a model that is gone ends every turn from then on
// (openai/codex#70411, #54423). It is one more try, and not a chain: two models, and what
// each of them said. And the one that could not is not asked first again, next turn.
func (tc *turnContext) sumUp(ctx context.Context, how *shortening, why engine.Handover) error {
	if why == engine.NoHandover {
		return tc.makeShort(ctx, how)
	}
	last, _ := tc.last.get()
	by, err := tc.as(last.by)
	if err == nil {
		how.by, how.longer = by, why == engine.Sealed
		err = tc.makeShort(ctx, how)
		how.by, how.longer = nil, false
		if err == nil || ctx.Err() != nil || errors.Is(err, ErrNotShorter) || errors.Is(err, ErrNoRoomToAsk) || !model.Elsewhere(err) {
			return err
		}
	}
	from, to := last.by.model, tc.cfg.Engine.ModelName
	if from == to { // of another family by now, and that is all (Sealed)
		return err
	}
	tc.absent.add(from)
	tc.emit(TurnEvent{engine.HandedOn{From: from, To: to, Err: err}})
	if then := tc.makeShort(ctx, how); then != nil {
		if ctx.Err() != nil {
			return then
		}
		return fmt.Errorf("%s could not sum it up (%w), nor could %s (%w)", from, err, to, then)
	}
	return nil
}

// mayAsk says whether the session could be on the model called name, as far as kcodex knows.
func (c *Config) mayAsk(name string) bool {
	st := c.Settings()
	st.Model = name
	return (c.Lookup == nil || c.Lookup(name).Origin != models.Synthetic) && (c.Check == nil || c.Check(st) == nil)
}

// absent are the models that once answered in this session, and could not be asked any more
// for a summary. One that answers again is back. It is for this session only, and not in its
// file: a server may have had a bad hour. Lesson 98.
type absent struct {
	mu    sync.Mutex
	names map[string]bool
}

func (g *absent) add(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.names == nil {
		g.names = map[string]bool{}
	}
	g.names[name] = true
}

func (g *absent) has(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.names[name]
}

func (g *absent) back(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.names, name)
}

// as is the turn as it would be on was, the model that answered last: for one request, the
// next that the server would have had from it. Its name, what it was asked to think and
// under which access program, and all that follows from its catalog entry (Lesson 24): how
// its tools are written, whether they are in the conversation, what pictures it takes. If
// one of them is another, so is the start of the request, and the server reads all of it at
// the price of new input, just when there is most of it.
//
// The rest is the turn's: the directory, the tools there are, the tier, which is how fast
// the user wants it now.
//
// An error: the session may not ask it any more, by what the administrator allows by now, or
// by what the host requires.
//
// Codex: with_model (core/src/session/turn_context.rs). It has the effort of this turn, if
// the old model knows that one. A user who changes the model and the effort at once pays for
// all of the conversation anew.
func (tc *turnContext) as(was answerer) (*turnContext, error) {
	st := tc.cfg.Settings()
	st.Model, st.Effort, st.Summary = was.model, was.effort, was.summary
	if check := tc.cfg.Check; check != nil {
		if err := check(st); err != nil {
			return nil, err
		}
	}
	by := *tc
	by.cfg = tc.cfg.withSettings(st)
	m := by.cfg.model()
	access := tc.cfg.Access
	access.Program, access.Auto = was.program, false
	program, err := access.For(m)
	if err != nil {
		return nil, err
	}
	by.asks, by.req, by.prompt = program, nil, nil
	by.history = by.cfg.pictures(tc.whole, m)
	return &by, nil
}
