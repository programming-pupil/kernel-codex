package engine

import (
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 105: what a session does while nobody is there.

// IdleLook: nobody has said anything for a while, and the server may drop the conversation from
// its cache soon. The session has looked whether to have a summary written before it does
// (compact.When.Idle), once, and this is what it saw. Not says why there is none; "": it is being
// written (CompactingAhead).
type IdleLook struct {
	Since time.Duration   // how long ago the server had the conversation last
	Left  time.Duration   // for how long it is sure to have it yet; 0: it may be gone
	Size  tokencount.Size // about how big the request for the summary is
	Bet   compact.Bet     // what it costs, and what it saves if somebody comes back
	Not   Unwritten
}

// Unwritten is why no summary is written while nobody is there.
type Unwritten string

// The reasons there are.
const (
	// TooLate: the cache may be gone. The computer slept, say. To write one now would cost what
	// it is to save.
	TooLate Unwritten = "too late"
	// Elsewhere: the next request finds nothing in the cache in any case: it is another
	// model's, or has other tools.
	Elsewhere Unwritten = "the next request is another"
	// NotKept: the server does not say that it put any of it in its cache, and so nobody knows
	// whether it has it, nor for how long.
	NotKept Unwritten = "the server does not say that it keeps it"
	// There: one is there, or being written, and another would not save enough.
	There Unwritten = "there is one"
	// TooLittle: it does not save enough for what it costs, or there are less tokens than the
	// user wants for it.
	TooLittle Unwritten = "too little to save"
	// LowQuota: what is left of the quota is for who is there.
	LowQuota Unwritten = "the quota is low"
	// NoWay: it cannot be written as things are. The next turn finds out why.
	NoWay Unwritten = "it cannot be written"
)

// AheadReady: the summary that was begun while nobody was there is written. The conversation is as
// it was. It takes its place if somebody comes back once the server has dropped that from its
// cache, or once it is too long; else it is not needed.
type AheadReady struct {
	Took  time.Duration
	Usage *codexapi.Usage // what the server counted of it; nil: nothing
	Left  time.Duration   // for how long the server is sure to have the conversation yet: it has read it again
}

func (IdleLook) isEvent()   {}
func (AheadReady) isEvent() {}
