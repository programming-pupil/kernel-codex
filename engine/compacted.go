package engine

import "github.com/programming-pupil/kernel-codex/tokencount"

// Lesson 95: the conversation gave way to a summary of it. The session sends
// these; the engine knows of no summary.

// Phase is when a conversation is made short. Lesson 96. Codex's CompactionPhase
// (analytics/src/facts.rs).
type Phase string

const (
	// Asked: the user said so.
	Asked Phase = ""
	// BeforeTurn: the user has said something, and with that the next request
	// would be too long.
	BeforeTurn Phase = "pre_turn"
	// WithinTurn: the turn is at work, and its next request would be.
	WithinTurn Phase = "mid_turn"
	// AfterTurn: the answer is there, and the next turn need not wait.
	AfterTurn Phase = "post_turn"
)

// Compacting: the conversation is about to be made short, by itself: the model is
// asked for the summary next. That takes some seconds in which nothing else
// happens, so whoever waits is told why. Lesson 96.
type Compacting struct {
	Phase Phase
	// Size is about how big the next request would be. Counted is what the line
	// counts of it, all or what came since the conversation was last made short, and
	// Line is where that is too much (compact.Line.Passed).
	Size          tokencount.Size
	Counted, Line int64
}

// NoSummary: request N was for a summary, and its reply, though it came whole,
// has none: Why is what it was instead ("it called exec_command"). Again says
// that the model is asked once more. If it is not, the turn ends with an error,
// and the conversation is as it was.
type NoSummary struct {
	N     int
	Why   string
	Again bool
}

// Compacted: a summary took the place of the conversation. It is in the history,
// and in the session's file, by now. Codex says no more than "Context compacted";
// what the summary says it keeps to itself, and people ask to see it
// (openai/codex#21468). It is what the model knows from here on: if something is
// missing, the user can say so.
type Compacted struct {
	Phase   Phase  // Lesson 96
	Summary string // as the model wrote it
	// Said is how many messages of the user's stayed, word for word; Left how
	// many did not, this time and before.
	Said, Left int
	// Before is about how big the next request would have been, and After about
	// how big it is now: with what the user has said, if that is what it is for
	// (BeforeTurn), else but for what they will say.
	Before, After tokencount.Size
}

func (Compacting) isEvent() {}
func (NoSummary) isEvent()  {}
func (Compacted) isEvent()  {}
