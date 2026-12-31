package compact

import (
	"fmt"
	"time"

	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 96: when a conversation is made short without being told to. There are
// three times to look: before a turn, between two requests of one, and at its end.
// What they look at is one thing, and is here.

// When says when a session makes its conversation short by itself. The zero value
// is Codex's default: before a turn and between its requests, once the model's
// line is reached, and never at a turn's end.
type When struct {
	// Off: never. Codex has no such setting. Its line can be moved, but no further
	// than 90% of the window; only a program that starts a thread can have none
	// (AutoCompactionDisabled in core/src/compact.rs).
	Off bool
	// Counts is what the line counts. "": Everything. Codex's
	// model_auto_compact_token_limit_scope.
	Counts Scope
	// AfterTurn, if more than 0, has it look at a turn's end too, once the answer is
	// there: from so many percent on of what the window leaves for the input. The next
	// turn need not wait then; if there is none, it was for nothing. Codex's
	// model_post_turn_compact_threshold_percent.
	AfterTurn int
	// Ahead, if more than 0, has the summary written while the turn goes on, from so many
	// percent of the window on. Once it is there, it takes its place between two requests,
	// and nobody has waited for it. Codex's model_async_compact_threshold_percent. Lesson 104.
	Ahead int
	// Idle, if more than 0, has a summary written while nobody is there: so long before the
	// server may drop the conversation from its cache, if it is worth it (Bet). It is put in if
	// they come back after that. IdleFrom is how many tokens there have to be for it. Codex has
	// no such thing. Lesson 105.
	Idle     time.Duration
	IdleFrom int64
	// Remind is with how many tokens left before the line the model is told that there is little
	// left, if it is told at all. 0: LeftToRemind says. Codex's reminder_threshold_tokens.
	// Lesson 106.
	Remind int64
}

// BeforeGone is what Idle is if nobody says. The request takes some seconds, and may have to be
// sent again. The later it goes, the better it is known that nobody came; but between ten minutes
// after the last request and two before the end that is worth some 1% (made-up sessions, as
// for Odds).
const BeforeGone = 5 * time.Minute

// MostBeforeGone is less than Idle can be: the half hour for which the server keeps what it has
// read. Before that has begun there is nothing to wait for.
const MostBeforeGone = 30 * time.Minute

// AheadPercent is what Ahead is if nobody says: a tenth of the window before the line.
//
// The line itself is not moved by that, and still it is as if it were: what is written at
// 80% is put in at 81 or 82, and the tenth above that is never used. Over 243 made-up
// sessions with gpt-6-luna's prices, of some twenty to two thousand requests, that is 12% more
// summaries; and 6% less to pay, for a short conversation is cheaper to send. Codex has 65:
// 45% more of them, and 18% less to pay. What a summary leaves out is gone, and that is what
// decides it here. At 85 it is too late: 3 of 100 have to be waited for after all.
//
// To hold the summary back till the line is there, and put it in only then, looks like the
// best of both, and is not. What came in the meantime stays word for word, so the next one is
// due that much sooner: as many summaries, and 7% more to pay than without any of this.
const AheadPercent = 80

// MostAhead is the most that Ahead can be. At 90% of the window the conversation is made short,
// and somebody waits.
const MostAhead = 89

// Check says what is wrong with w: something it counts that is not there, a part of
// the window that is none.
func (w When) Check() error {
	switch w.Counts {
	case "", Everything, Since:
	default:
		return fmt.Errorf("a line that counts %q: want %q or %q", w.Counts, Everything, Since)
	}
	if w.AfterTurn < 0 || w.AfterTurn > 100 {
		return fmt.Errorf("a line at %d%% after a turn: want 0 to 100", w.AfterTurn)
	}
	if w.Ahead < 0 || w.Ahead > MostAhead {
		return fmt.Errorf("a summary written ahead from %d%% of the window: want 1 to %d, or 0 for never", w.Ahead, MostAhead)
	}
	if w.Idle < 0 || w.Idle >= MostBeforeGone {
		return fmt.Errorf("a summary written %v before the cache is gone: want less than %v, or 0 for never", w.Idle, MostBeforeGone)
	}
	if w.IdleFrom < 0 {
		return fmt.Errorf("a summary written while nobody is there from %d tokens on: want 0 or more", w.IdleFrom)
	}
	if w.Remind < 0 {
		return fmt.Errorf("the model told of the room with %d tokens left: want 0 or more", w.Remind)
	}
	return nil
}

// Scope is what a line counts.
type Scope string

const (
	// Everything the next request has in it.
	Everything Scope = "total"
	// Since is what came since the conversation was last made short, or began: not
	// what the first request after that had in it, the prompt, the tools, the
	// summary. With a line far below the window, those may take most of it.
	Since Scope = "body_after_prefix"
)

// Line is where a conversation is long enough. The zero value is nowhere: of a
// model whose window nobody knows.
type Line struct {
	// At is the line, in tokens, of what Counts says. 0: there is none.
	At     int64
	Counts Scope
	// Window is what the model takes. It is a line of its own, whatever At counts:
	// past it a request is refused. 0: not known.
	Window int64
	// AfterTurn is When's.
	AfterTurn int
	// Ahead is where a summary is to be begun while the turn goes on, in tokens, of what
	// Counts says. 0: nowhere. It is always before At. Lesson 104.
	Ahead int64
}

// Line is the line for a conversation with m.
//
// It is not the end of the window. The request for the summary has the whole
// conversation in it, and a page more, and the reply must have room, too: 5% of the
// window are not for the input (models.Info.UsableContextWindow), and the line is
// another 5% before that. An output that comes in there fits.
//
// Where it counts everything, 90% of the window is the most it can be
// (models.Info.AutoCompactThreshold). Where it does not, it is what the user said:
// Codex does not hold that to anything but the window.
func (w When) Line(m models.Info) Line {
	if w.Off {
		return Line{}
	}
	l := Line{At: m.AutoCompactThreshold(), Counts: Everything, Window: m.UsableContextWindow(), AfterTurn: w.AfterTurn}
	if w.Counts == Since {
		l.Counts = Since
		if m.AutoCompactTokenLimit > 0 {
			l.At = m.AutoCompactTokenLimit
		}
	}
	if w.Ahead > 0 { // with no line it comes to 0
		// A user may have moved the line down, and said nothing of this: so it goes along, a
		// ninth of the way before it, as 80 is before 90.
		l.Ahead = min(m.ResolvedContextWindow()*int64(w.Ahead)/100, l.At-l.At/9)
	}
	return l
}

// Nears says that a request of total tokens is over Ahead, whether it is over the line or not.
// first is Passed's.
func (l Line) Nears(total, first int64) bool {
	if l.Counts == Since {
		if first <= 0 {
			return false
		}
		total -= first
	}
	return l.Ahead > 0 && total >= l.Ahead
}

// Passed is what the line counts of a request of total tokens, and at how many the
// request is over: that many it is. 0, 0: it is not. first is how many the first
// request had since the conversation was last made short, or began; 0: there was none
// yet, and nothing came after it.
func (l Line) Passed(total, first int64) (counted, at int64) {
	if l.Window > 0 && total >= l.Window {
		return total, l.Window
	}
	counted = total
	if l.Counts == Since {
		if counted = 0; first > 0 {
			counted = max(total-first, 0)
		}
	}
	if l.At > 0 && counted >= l.At {
		return counted, l.At
	}
	return 0, 0
}

// Above is the line for a conversation of which least tokens stay, whatever a summary
// says: the tools, the instructions, the user's own words. If those are over the line
// by themselves, then so is every request, and a line that counts all of it would
// have the conversation made short again before each. So it counts what comes after
// them.
func (l Line) Above(least int64) Line {
	if l.At > 0 && least >= l.At {
		l.Counts = Since
	}
	return l
}

// PassedAfterTurn is Passed for the end of a turn. total is what the next request has
// before the user has said anything.
func (l Line) PassedAfterTurn(total, first int64) (counted, at int64) {
	if l.AfterTurn <= 0 {
		return 0, 0
	}
	if counted, at = l.Passed(total, first); at > 0 {
		return counted, at
	}
	if at = l.Window * int64(l.AfterTurn) / 100; at > 0 && total >= at {
		return total, at
	}
	return 0, 0
}
