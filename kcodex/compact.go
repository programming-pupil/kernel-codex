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
	var done Compacted
	_, err := s.run(ctx, func(ctx context.Context) (session.TurnStart, error) {
		return s.s.StartCompact(ctx, keep)
	}, func(ev Event) {
		if c, ok := ev.(Compacted); ok {
			done = c
		}
		if on != nil {
			on(ev)
		}
	})
	return done, err
}
