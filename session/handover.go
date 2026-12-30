package session

import (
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
