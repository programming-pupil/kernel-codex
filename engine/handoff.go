package engine

import (
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 109: the session writes down what another one needs, for a job. The session sends
// these; the engine knows of no other session.

// HandingOff: the model is asked for that next. It reads all of the conversation once more,
// and that takes some seconds.
type HandingOff struct {
	Size tokencount.Size // about how big the conversation is
	Said int             // how many things the user has said, which it is to pick from
	// By is the model that is asked, if it is not the turn's, and Why is why, as for a
	// summary (Compacting). From is what it reads.
	By   string
	Why  Handover
	From Source
}

// HandedOff: it is written, and nothing has come of it yet: no session is opened, and the
// one that wrote it is as it was.
type HandedOff struct {
	Brief *handoff.Brief
}

func (HandingOff) isEvent() {}
func (HandedOff) isEvent()  {}
