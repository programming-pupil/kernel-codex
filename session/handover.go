package session

import (
	"context"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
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

// handover says why the model that answered last is to sum the conversation up, if it is,
// for the turn to go on with m. size is about how big the turn's next request is, and due
// that this is too much for m.
func (tc *turnContext) handover(m models.Info, size int64, due bool) engine.Handover {
	last, _ := tc.last.get()
	if tc.cfg.Lookup == nil || last.by.model == "" {
		return engine.NoHandover
	}
	was := tc.cfg.windows.on(last.by.model, tc.cfg.Lookup(last.by.model))
	was.CompHash = last.by.compHash
	return handing{was: was, now: m, due: due, refused: tc.short.refused != nil, size: size, sealed: sealed(tc.history.ForPrompt())}.why()
}

// sumUp has the conversation made short: by the model that answered last if why says so, by
// the turn's else.
func (tc *turnContext) sumUp(ctx context.Context, how *shortening, why engine.Handover) error {
	if why == engine.NoHandover {
		return tc.makeShort(ctx, how)
	}
	last, _ := tc.last.get()
	by, err := tc.as(last.by)
	if err != nil {
		return err
	}
	how.by = by
	defer func() { how.by = nil }()
	return tc.makeShort(ctx, how)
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
