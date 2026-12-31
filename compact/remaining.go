package compact

import (
	"cmp"

	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: how much more goes into a conversation, before something is done about its
// length.

// Remaining is how much that is, about, and what is done then.
type Remaining struct {
	// Tokens is about how many there may come yet. 0: none, it is now.
	Tokens int64
	// Known is whether anybody can say. Of a model whose window nobody knows, nobody can, and
	// then it is said that it is not known, and not that there is none, or plenty.
	Known bool
	// Guessed is how many of the tokens that are there already no reply has counted. What Tokens
	// is off by comes from those.
	Guessed int64
	Then    Then
}

// Then is what is done once none remain.
type Then string

const (
	// SummedUp: the conversation is made short, and the turn goes on. Whoever works in it has
	// no reason to hurry.
	SummedUp Then = "summed up"
	// Ends: nothing is, and the turn ends where it is.
	Ends Then = "ends"
)

// LeftToRemind is how few tokens are little, of a conversation with m that is long enough at l:
// what the user says; else what the model's entry says, else as many as in each entry of Codex's
// that says any, 6,144; and of those two no more than an eighth of what there is to begin with,
// for the number is for a window of 272,000, and people have smaller ones.
func (w When) LeftToRemind(m models.Info, l Line) int64 {
	if w.Remind > 0 {
		return w.Remind
	}
	return min(cmp.Or(m.ModelMessages.TokenBudget.ReminderThresholdTokens, 6_144), cmp.Or(l.At, l.Window)/8)
}

// Left is how many tokens more a request of total tokens may have before it is over the line,
// or does not fit in the window, whichever comes first; first is Passed's. It is 0 for just
// those requests that Passed says are over. known: false if there is neither line nor window.
//
// The line is where something happens, so that is what counts here, and not the window, which
// is never filled. A person is shown the window (tokencount.Size.PercentLeft): they want to
// know how full it is, not when to stop. Codex takes the lesser of the two as well
// (base_window_tokens_remaining in core/src/session/context_window.rs).
func (l Line) Left(total, first int64) (left int64, known bool) {
	if l.At > 0 {
		counted := total
		if l.Counts == Since {
			if counted = 0; first > 0 {
				counted = max(total-first, 0)
			}
		}
		left, known = max(l.At-counted, 0), true
	}
	if l.Window > 0 {
		if w := max(l.Window-total, 0); !known || w < left {
			left, known = w, true
		}
	}
	return left, known
}
