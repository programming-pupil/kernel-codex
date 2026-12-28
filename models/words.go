package models

import (
	"fmt"
	"strings"
)

// Lesson 79: a thing kcodex tells the model has words of kcodex's own, and
// may have others for one model, in that model's catalog entry
// (ModelMessages). A sentence that sets one model right may do nothing for
// the next, or harm; so it is changed for the one it was tried on, and the
// others are left alone.

// Words are what the model is told, and whose they are. Codex's
// ResolvedMessage (prompts/src/model_messages.rs), Catalog or Bundled.
type Words struct {
	Text string
	// Catalog: they are the model's entry's, not kcodex's own; so they are
	// even if the two are letter for letter the same.
	Catalog bool
}

// Rule is what the words of an entry must be to be used. Codex has one for
// each sort of words: what a filter says takes 512 bytes, how to use apps
// 800; an empty text there means "say nothing", here it means nothing was
// written. The comments on Codex's ModelMessages (protocol/src/
// openai_models.rs) say which is which. This is so that a kcodex that reads
// one more key says its rule, and does not write it again.
type Rule struct {
	// Max is the most bytes there may be; 0: any number. What is longer is
	// not cut: half a rule may say the opposite of the whole.
	Max int
	// Blank: a text with nothing in it, or only space, is used as it is:
	// the model is told nothing. Without it such a text is no words at all.
	Blank bool
}

// Choose is what the model is told: the entry's words, if it has any and
// they hold to r; else kcodex's own. The error says why the entry's are not
// used, and names key, where in the entry they are. nil is no words, and no
// mistake. Codex says nothing of a text it does not use, and whoever wrote
// it finds out by looking at what was sent.
func (r Rule) Choose(key string, entry *string, own string) (Words, error) {
	switch {
	case entry == nil:
		return Words{Text: own}, nil
	case !r.Blank && strings.TrimSpace(*entry) == "":
		return Words{Text: own}, fmt.Errorf("%s has nothing in it", key)
	case r.Max > 0 && len(*entry) > r.Max:
		return Words{Text: own}, fmt.Errorf("%s has %d bytes, more than %d", key, len(*entry), r.Max)
	}
	return Words{Text: *entry, Catalog: true}, nil
}
