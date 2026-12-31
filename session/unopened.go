package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 103: a part of the conversation is as the server made it, and the turn's model
// cannot open it. Sent as it is, the server says no, this time and every time. So it is made
// short again, into something that anyone can read. Two could do that. The turn's own model,
// if it reads what was said before the server made something of it; that is in the session's
// file. Or one that can open what the server made, and sums that up.
//
// Which first? The two were tried on one conversation, ten things to remember in it, with
// gpt-6-luna (2026-12-31). From what was said it wrote down 8, 6 and 9 of them, from what
// the server had made of it 6, 5 and 7: what is not in there, no one can take out of it. After
// the server had done it three times over, 9 and 6 against 5 and 5. On another conversation
// there was nothing between them. So what was said comes first, and the other model second.
//
// It costs more, for nobody has it in the cache: the whole of it at the price of new input,
// 5,065 tokens against 2,300. That is once, and the new model would have read as much for the
// first time anyway, had the conversation not been made short.
//
// Codex has neither. It asks the model before (Lesson 98), which gets what the server made; and
// when that one is not there, the turn fails, and so does each after it (openai/codex#54423,
// #48949).

// half is how much of what was said the turn's model has to have room for, in percent, to be
// asked first. With the oldest half of the conversation left out, its summary still had 8 and
// 7 of the ten. With two thirds left out it had 5, no more than from what the server made.
const half = 50

// writer is one who can write the summary, and what of.
type writer struct {
	model string
	by    *turnContext // the turn as it would be on it (as); the turn itself, if it is its model
	of    *original    // nil: of the conversation as the session has it
	no    error        // why it may not be asked; nil: it may
	lost  error        // why there is nobody after it: what was said is not to be had; nil: that is not why
}

// writers are who is to be asked for the summary, for the turn to go on with m, one after the
// other: two at the most.
func (tc *turnContext) writers(m models.Info, how *shortening, why engine.Handover) ([]writer, error) {
	own := writer{model: m.Slug, by: tc}
	last, _ := tc.last.get()
	switch why {
	case engine.NoHandover:
		return []writer{own}, nil
	case engine.Sealed:
		return tc.reopen(m, how)
	}
	by, err := tc.as(last.by)
	return []writer{{model: last.by.model, by: by, no: err}, own}, nil
}

// reopen are the writers if there is a part that m cannot open.
func (tc *turnContext) reopen(m models.Info, how *shortening) ([]writer, error) {
	made := tc.last.madeBy()
	said, lost := tc.original()
	if lost == nil {
		_, lost = said.upTo(how.fresh > 0)
	}
	if errors.Is(lost, context.Canceled) {
		return nil, lost
	}
	other, can := tc.opener(m, made)
	own := writer{model: m.Slug, by: tc, of: &said}
	switch {
	case lost != nil && !can:
		un := tc.stuck(m)
		un.Lost, un.Gone = lost, tc.noBack(made.Model)
		return nil, un
	case lost != nil:
		other.lost = lost
		return []writer{other}, nil
	case !can:
		return []writer{own}, nil
	case tc.roomFor(own, how) >= half:
		return []writer{own, other}, nil
	}
	if other.of = &said; tc.roomFor(other, how) < half {
		other.of = nil // it opens what the server made, and that is short
	}
	return []writer{other, own}, nil
}

// roomFor is how much of an original w's model has room for, in percent.
func (tc *turnContext) roomFor(w writer, how *shortening) int64 {
	m := w.by.cfg.model()
	items, err := w.of.upTo(how.fresh > 0)
	window := m.ResolvedContextWindow()
	if err != nil || window <= 0 {
		return 100
	}
	items = readBy(w.by, items)
	all := lastTurn{}.size(0, items, w.by.cfg.requestTools(m, items), window).Total()
	said := tokencount.Items(items)
	room := min(m.UsableContextWindow(), window-replyRoom(window)) - (all - said)
	if said <= 0 {
		return 100
	}
	return min(100, max(0, room*100/said))
}

// opener is a model that can open what made has made, and that is not m; false: there is none
// that can be asked. The one that answered last, if it can: it has read all of
// it, and the server has that in its cache for it. Else the one it was made with.
//
// That the catalog does not have it is no reason: the server made it with that model, and so it
// had it (gpt-5.4-nano, say, 2026-12-31).
//
// Only at the server that made it: a session has one provider at a time, and another's model
// of that name is another's.
func (tc *turnContext) opener(m models.Info, made rollout.SealedBy) (writer, bool) {
	if made.Provider != "" && made.Provider != tc.cfg.provider() {
		return writer{}, false
	}
	last, _ := tc.last.get()
	for _, a := range []answerer{last.by, {model: made.Model, compHash: made.CompHash}} {
		if a.model == "" || a.model == m.Slug || tc.absent.has(a.model) {
			continue
		}
		info := models.Info{Slug: a.model}
		if tc.cfg.Lookup != nil {
			info = tc.cfg.Lookup(a.model)
		}
		if tc.cfg.opens(info, made) == cannotOpen || tc.unread.sealedFor(a.model) != nil {
			continue
		}
		if by, err := tc.as(a); err == nil {
			return writer{model: a.model, by: by}, true
		}
	}
	return writer{}, false
}

// UnopenedError is why a turn ended without an answer: a part of the conversation is as the
// server made it, the turn's model cannot open it, and nobody could, or would, make it short
// again. The conversation is as it was, the user's words in it. Lesson 103.
type UnopenedError struct {
	Model string           // the model the turn asked for
	By    rollout.SealedBy // who made it
	At    string           // the provider the session is with, by its id
	// Said is what the server said to it; nil: it was not sent.
	Said error
	// Off: auto_compaction is off, and nobody makes a conversation short unasked.
	Off bool
	// Lost is why what was said before is not to be had; nil with Off.
	Lost error
	// Asked is who can open it, and was asked to sum it up; "": there was nobody to ask. It
	// could not: Err.
	Asked string
	Err   error
	// Gone: who made it is not there any more, or may not be asked. There is no going back to it.
	Gone bool
}

// noBack says that the model called name was not there when it was asked, or may not be asked, or
// cannot open what it had made itself: with another key, it does not.
func (tc *turnContext) noBack(name string) bool {
	_, err := tc.as(answerer{model: name})
	return err != nil || tc.absent.has(name) || tc.unread.sealedFor(name) != nil
}

// notForUs says whether err is that the server does not have the model, or not for this key: it
// will not have it tomorrow. A busy one, or one over its limit, is worth waiting for.
func notForUs(err error) bool {
	var ae *codexapi.APIError
	return errors.As(err, &ae) && (ae.StatusCode == http.StatusNotFound || ae.StatusCode == http.StatusForbidden || ae.Code == "model_not_found")
}

// stuck is the error for that, as far as the turn knows by itself.
func (tc *turnContext) stuck(m models.Info) *UnopenedError {
	return &UnopenedError{Model: m.Slug, By: tc.last.madeBy(), At: tc.cfg.provider(), Said: tc.unread.sealedFor(m.Slug)}
}

func (e *UnopenedError) Unwrap() []error { return []error{e.Said, e.Err, e.Lost} }

func (e *UnopenedError) Error() string {
	s, back := "a part of the conversation is as the server made it", "the model that it was made with"
	if e.By.Model != "" {
		s, back = s+", with "+e.By.Model, e.By.Model
	}
	if s += fmt.Sprintf(", and %s cannot open it", e.Model); e.Said != nil {
		s += fmt.Sprintf(" (%v)", e.Said)
	}
	if e.By.Provider != "" && e.By.Provider != e.At {
		back += " at " + e.By.Provider // that is where it was made
	}
	if e.Off {
		return s + ". auto_compaction is off: make the conversation short again, from what was said (kcodex exec compact), or go back to " + back
	}
	if e.Asked == "" {
		s += ", nor is there another model to sum it up"
	} else {
		s += fmt.Sprintf(", and %s could not sum it up (%v)", e.Asked, e.Err)
	}
	s += fmt.Sprintf("; what was said before is not to be had: %v. ", e.Lost)
	if e.Gone {
		return s + "Start a new session"
	}
	return s + "Go on with " + back + ", or start a new session"
}
