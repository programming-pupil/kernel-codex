package kcodex

import (
	"context"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 109: one session hands off to another, for a job.

// Types of what Handoff writes and reports.
type (
	// Brief is what a session starts with that was opened from another one, for a job: what
	// the user wants, what they said before and still holds, what kcodex knows, what the
	// model wrote down. Its Markdown is for the user to read and to change, and ParseBrief
	// reads that.
	Brief = handoff.Brief
	// HandingOff is what Handoff reports before it asks the model, HandedOff the Brief.
	HandingOff = engine.HandingOff
	HandedOff  = engine.HandedOff
	// BriefTooLongError is StartWith's: a Brief that is too long to start with.
	BriefTooLongError = handoff.TooLongError
)

// ErrNothingToHandOff and ErrNoJob are Handoff's: the model was not asked. The same values as
// session's.
var (
	ErrNothingToHandOff = session.ErrNothingToHandOff
	ErrNoJob            = session.ErrNoJob
)

// ParseBrief is the Brief that a draft says, as Brief.Markdown wrote it and a person has
// changed it since: what they wrote under a heading is said in that heading's voice.
func ParseBrief(draft string) (*Brief, error) { return handoff.Parse(draft) }

// Handoff writes down what another session needs to do job, which is what the user wants next,
// in their words. Nothing starts yet: show it to the user (Brief.Markdown), and start a session
// with what they made of it (StartOptions.From), and run it with Brief.Job.
//
// The other ways to go on are Fork, which takes along all that was said, Compact, for the same
// job in a conversation that has got long, and NewWindow. This one is for the next job, when
// little of what was said matters for it and that little would be missed.
//
// It is a turn, and Handoff runs it as Run runs one. The session is after it as it was before,
// whatever came of it: only its account has one request more, about as large as the one for a
// summary. An error means that there is no Brief.
func (s *Session) Handoff(ctx context.Context, job string, on func(Event)) (*Brief, error) {
	var b *Brief
	_, err := s.run(ctx, func(ctx context.Context) (session.TurnStart, error) { return s.s.StartHandoff(ctx, job) }, func(ev Event) {
		if h, ok := ev.(HandedOff); ok {
			b = h.Brief
		}
		if on != nil {
			on(ev)
		}
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// OpenedFrom is what the session was started with from another one, nil if it was not. It is
// in the session's file: that session may be gone.
func (s *Session) OpenedFrom() *Brief { return s.s.Config().HandedOff }

// opening is b as a session starts from it that works in dir, with a model of that window.
func opening(b *Brief, dir string, window int64) (*Brief, error) {
	if b == nil {
		return nil, nil
	}
	c := *b
	c.Left = nil
	if c.Job == "" {
		return nil, ErrNoJob
	}
	c.Check(dir)
	if err := c.Fits(window); err != nil {
		return nil, err
	}
	return &c, nil
}
