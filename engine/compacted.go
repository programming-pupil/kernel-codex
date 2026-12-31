package engine

import (
	"time"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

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

// Handover is why the summary is asked of the model that answered last, and not of the
// one the turn asks. Lesson 98.
type Handover string

const (
	// NoHandover: the turn's own model writes it.
	NoHandover Handover = ""
	// SmallerWindow: the turn's model takes less than the one before, and the
	// conversation is over its line. Codex's CompactionReason::ModelDownshift.
	SmallerWindow Handover = "smaller_window"
	// TookLess: the turn's model was thought to take as much, and its server refused the
	// first request. The one before has read all of that.
	TookLess Handover = "took_less"
	// Sealed: the server has made a part of the conversation into something that only the
	// models of one family read, and the turn's is of another. Codex's
	// CompactionReason::CompHashChanged. It is not said by this that the one before sums it
	// up: Lesson 103, Unopened.
	Sealed Handover = "sealed"
)

// Source is what a summary is written of. Lesson 103.
type Source string

const (
	// FromHistory: of the conversation as the session has it.
	FromHistory Source = ""
	// FromSaid: of all that was said, as the session's file has it.
	FromSaid Source = "as_said"
	// FromSummary: of the last summary there was, and all that was said since, as the file
	// has it.
	FromSummary Source = "since_summary"
	// FromNewWindow: of what a new context window started with, and all that was said since, as
	// the file has it. Lesson 107.
	FromNewWindow Source = "since_new_window"
)

// Compacting: the conversation is about to be made short, by itself: the model is
// asked for the summary next. That takes some seconds in which nothing else
// happens, so whoever waits is told why. Lesson 96. If the user asked for it (Asked), it
// is told only that another model does it, if one does.
type Compacting struct {
	Phase Phase
	// Size is about how big the next request would be. Counted is what the line
	// counts of it, all or what came since the conversation was last made short, and
	// Line is where that is too much (compact.Line.Passed).
	Size          tokencount.Size
	Counted, Line int64
	// Refused is what the server said, if that is why: it found the request too long,
	// which kcodex had not. nil: it did not come to that. Lesson 97.
	Refused error
	// By is the model that is asked for the summary, if it is not the turn's, and Why is
	// why: it is the one that answered last. Lesson 98.
	By  string
	Why Handover
	// Unopened is what cannot be opened, if that is why, and From what the summary is
	// written of. Lesson 103.
	Unopened *Unopened
	From     Source
	// Reads is about how many tokens of the conversation there are to be read for it, if
	// From is not FromHistory: more than Size has, most of the time, and none of it cached.
	Reads int64
	// Ahead: the summary was begun before (CompactingAhead), and is not there yet: the turn
	// waits for that one, and asks for no other. Lesson 104.
	Ahead bool
}

// CompactingAhead: a summary of the conversation, as it is now, is being written on the side,
// for it is getting near the line. The turn goes on meanwhile. Once it is there it takes its
// place, before one of the next requests (Compacted.Ahead), or it does not (AheadDropped).
// Lesson 104.
type CompactingAhead struct {
	Size tokencount.Size // about how big the request for it is
	Line int64           // where the next request would be too long; 0: it is not there yet
	// Idle: it is not near the line, but nobody is there, and the server may drop the
	// conversation from its cache soon (IdleLook). Lesson 105.
	Idle bool
}

// AheadDropped: nothing came of the summary that was written on the side, and Err is why. The
// conversation is as it was, and is made short when it has to be; or, Overtaken, it is short
// already, without that one: the user had it made short in their own way, say.
type AheadDropped struct {
	Err  error
	Took time.Duration // 0: it was not done yet
	// Written: there was one, and it is of no use.
	Written, Overtaken bool
}

// Ahead is what there is to say of a summary that was written on the side.
type Ahead struct {
	By           string        // the model that wrote it, if it is not the turn's
	Took, Waited time.Duration // how long that took; how long of it the turn had to wait
	Kept         int           // how many items came since, and stay as they are, after it
	// Idle: it was written while nobody was there. Cold: it is put in for the server may have
	// dropped the conversation from its cache; Away is how long ago it had that last. Lesson 105.
	Idle, Cold bool
	Away       time.Duration
}

// HandedOn: From, the model that answered last, was to write the summary, and could not,
// or may not be asked: Err says why. To, the turn's, writes it, after this. It is asked
// once: there is nobody else. Lesson 98. Since Lesson 103 it may be the other way about; and
// Of is what To writes it of.
type HandedOn struct {
	From, To string
	Err      error
	Of       Source
	// Sealed: a part of the conversation is as the server made it, From could not open that,
	// and To can. Lesson 103.
	Sealed bool
}

// SummaryCut: the request for the summary, which goes out next, does without a part of
// the conversation, for all of it does not fit the window. The conversation itself is as
// it was. What is said of it in the summary may be less for it: whoever reads that should
// know why. Lesson 97.
type SummaryCut struct {
	Left compact.LeftOut
	// Size is about how many tokens the request has now, and Room how many it may have.
	Size, Room int64
	// Refused is what the server said to the request before, which was too long; nil: it
	// is the first, and kcodex found out by itself.
	Refused error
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
	Summary string // as the model wrote it; "" if Sealed is not nil
	// Sealed: the server made the conversation short, and there is nothing to read. nil:
	// the model wrote Summary. Lesson 102.
	Sealed *SealedFor
	// New: it is a new context window, and nobody summed up what was before. Summary is "" then.
	// nil: somebody did. Lesson 107.
	New *NewWindow
	// Of is what Summary was written of: if it is not FromHistory, the conversation was short
	// before, too, and the summary took the place of what could not be opened. Lesson 103.
	Of Source
	// Said is how many messages of the user's stayed, word for word; Left how
	// many did not, this time and before. What they said while the summary was
	// written stays too, and is in Ahead.Kept.
	Said, Left int
	// Going is what goes on: the calls that started it are gone, and the model was told
	// anew what it is. nil: nothing does. Lesson 99.
	Going *Going
	// Still is what the model was given before and has, or knows where to find, and what
	// it lost for want of room. nil: nothing. Lesson 100.
	Still *Still
	// Ahead: it was written on the side, while the turn went on. nil: the turn waited for all
	// of it. Lesson 104.
	Ahead *Ahead
	// Before is about how big the next request would have been, and After about
	// how big it is now: with what the user has said, if that is what it is for
	// (BeforeTurn), else but for what they will say.
	Before, After tokencount.Size
}

// SealedFor is what is known of what the server made of a conversation: with which model it
// was asked, and of which family that is, for only they can read it; and how many characters
// it has, all of which say nothing. Lesson 102.
type SealedFor struct {
	Model, CompHash string
	Chars           int
}

// NewWindow is what there is to say of a new context window: next to nothing is in it, and that
// was nobody's decision but the model's, if not ByUser. The user should see that, and what it
// took along: all that was before is in the session's file, and can be had back (rollback).
// Lesson 107.
type NewWindow struct {
	ByUser bool
	Note   string // what the model noted for itself, as it asked for it; "" if the user did
	// Answers is how many of the answers it gave the user are there, besides Said of their
	// messages; Calls how many calls, with what they returned, are not there any more.
	Answers, Calls int
}

// NotByServer: the server was to make the conversation short, and does not: Err is why.
// The model is asked for a summary instead, after this. Lesson 102.
type NotByServer struct {
	// N is the number of the turn's last request by then: the one that failed, if the
	// server was asked.
	N   int
	Err error
	// Never: it is not asked again in this session. It would do the same.
	Never bool
}

// Going is what of the model's outlives a summary.
type Going struct {
	Commands []int // the IDs of the sessions of exec_command
	Scripts  []int // the cell IDs of exec's
	// Stored is how many values the scripts keep, Questions how many questions wait for
	// an answer of the user's (request_user_input_async).
	Stored, Questions int
}

// Still is what of the things the model was given a summary did not take from it.
type Still struct {
	// Tools are the names of those it had to look for, called, and can call now. A script
	// calls them by another name than the model does: billing__refund, billing.refund.
	Tools []string
	// Brought is how much of what the program brought along is there as it was.
	Brought int
	// Outputs and Pictures are how many it was told the files of.
	Outputs, Pictures int
	// Lost is the other way about: the keys of what the program brought, and has not taken
	// back, that there was no room for, several long things in a small window. The model
	// knows no more of it, and nobody but the program can say it again; it need only bring
	// it once more.
	Lost []string
}

func (Compacting) isEvent()      {}
func (CompactingAhead) isEvent() {}
func (AheadDropped) isEvent()    {}
func (SummaryCut) isEvent()      {}
func (HandedOn) isEvent()        {}
func (NoSummary) isEvent()       {}
func (NotByServer) isEvent()     {}
func (Compacted) isEvent()       {}
