package session

import (
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: how much more goes into the conversation is worked out here, and nowhere else.
// What the model is told, by a tool or without asking, how much of a tool's output it gets,
// and what the program hears (engine.RequestSent.Remaining), all come from it.

// remaining is how much more goes into the conversation of the turn, as it is now, on model m.
func (tc *turnContext) remaining(m models.Info) compact.Remaining {
	line, then := tc.cfg.AutoCompact.Line(m), compact.SummedUp
	if tc.cfg.AutoCompact.Off {
		line, then = compact.Line{Window: m.UsableContextWindow()}, compact.Ends
	}
	size := tc.size(m, nil)
	last, _ := tc.last.get()
	left, known := line.Above(tc.short.stays).Left(size.Total(), last.first)
	return compact.Remaining{Tokens: left, Known: known, Guessed: size.Estimated, Then: then}
}
