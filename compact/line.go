package compact

import (
	"fmt"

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
}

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
	return l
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
