package kcodex

import (
	"context"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 95: a conversation made short.

// ErrNothingToCompact and ErrNotShorter: Compact found nothing to do, or did
// nothing for it. The same values as session's.
var (
	ErrNothingToCompact = session.ErrNothingToCompact
	ErrNotShorter       = session.ErrNotShorter
	// ErrNothingToLeave is NewWindow's: nothing was done since the last window, or at all.
	// Lesson 107.
	ErrNothingToLeave = session.ErrNothingToLeave
)

// ByModel and ByServer are the values of Config.CompactBy. Lesson 102.
const (
	ByModel  = compact.ByModel
	ByServer = compact.ByServer
)

// Compact makes the conversation short: the model writes a summary of it, which
// then takes its place, with the instructions and the latest of the user's
// messages. keep is what the user wants kept above all, in their words; "" for
// nothing in particular. It is worth it when the conversation has got long and
// what comes next needs little of it: every request carries all of it, and in the
// end it does not fit. What is not in the summary, the model does not know any
// more.
//
// It is a turn, and Compact runs it as Run runs one: on hears of the requests,
// and of a reply without a summary (NoSummary), last of Compacted, which is
// returned too. An error means that the conversation is as it was, whatever went
// wrong: the model wrote nothing, or went on with the task instead, the connection
// broke, ctx ended. Only once there is a summary, whole, is anything replaced.
//
// With Config.CompactBy it may be the server that makes it short: Compacted has Sealed
// then, and no Summary. Lesson 102.
//
// The conversation stays in the session's file; a session resumed goes on from
// the short one. Rollback, to a turn before this one, brings the long one back.
//
// Codex's /compact, its app-server's thread/compact/start.
func (s *Session) Compact(ctx context.Context, keep string, on func(Event)) (Compacted, error) {
	return s.shorten(ctx, func(ctx context.Context) (session.TurnStart, error) { return s.s.StartCompact(ctx, keep) }, on)
}

// NewWindow leaves behind what was done in the conversation, and nobody sums it up. The model goes
// on from the user's messages and the answers they got, word for word, and from what it finds on
// the disk. That does for work that has little to do with the work before, and costs no request.
// The commands that run go on, and the model is told of them.
//
// It is a turn, too, and reports Compacted, with New. Rollback, to a turn before this one, brings
// it all back. It is not Codex's /new or /clear, which start another session. Lesson 107.
func (s *Session) NewWindow(ctx context.Context, on func(Event)) (Compacted, error) {
	return s.shorten(ctx, s.s.StartNewWindow, on)
}

// shorten runs the turn that start starts, and returns what it made of the conversation.
func (s *Session) shorten(ctx context.Context, start func(context.Context) (session.TurnStart, error), on func(Event)) (Compacted, error) {
	var done Compacted
	_, err := s.run(ctx, start, func(ev Event) {
		if c, ok := ev.(Compacted); ok {
			done = c
		}
		if on != nil {
			on(ev)
		}
	})
	return done, err
}
