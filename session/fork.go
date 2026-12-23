package session

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 45: a session forked from another starts from its history, read
// back (Restore), as a resumed one does; and two things more.
//
// The history may end in a turn that has not ended: the other session is
// in the middle of one as it is forked. That turn is the other session's
// to go on with, not the fork's: the fork says it was stopped, as if the
// user had stopped it there, the marker in its history for the model, a
// turn_aborted in its file. Codex does the same as it snapshots a thread
// in the middle of a turn (ForkSnapshot::Interrupted, its
// snapshot_turn_state and fork_history_from_snapshot).
//
// And the requests a conversation sends say, at the top level, the effort
// its first turn pinned (Lesson 24): the prefix the server caches stays
// what it was. That pin is in memory only, and a session read back from
// its file pins afresh on its first turn, with the effort it runs with:
// if the effort changed since, its prefix is another, and the cache of
// all the history is lost. A fork of a session open in the process can
// take the pin over (Pinned, Config.Pinned); Codex does so only for a
// fork in its experimental prediction mode, whose source must be running
// (fork_config: "Keep the parent's effort pin"), and lets an ordinary
// fork pin afresh.

// Interrupt says that the turn the history leaves open, if any, was
// stopped: it puts the marker a stopped turn leaves in the history, and
// returns the lines that say so, for the fork's file: the marker, and a
// turn_aborted. None if no turn is open. Calls the turn left without an
// output are answered "aborted" already (Restore).
func (r *Restored) Interrupt() []rollout.Item {
	if r.open == "" {
		return nil
	}
	marker := codexapi.UserMessage(turnAbortedMarker)
	r.items = append(r.items, marker)
	aborted, _ := persisted(Event{ID: r.open, Msg: TurnAborted{Reason: Interrupted}})
	r.open, r.program = "", ""
	return []rollout.Item{{Type: rollout.ResponseItemLine, Payload: marker}, aborted}
}

// Pinned is the effort a conversation's requests send at the top level,
// and the model it was pinned for: none, if Model is "" (Lesson 24).
type Pinned struct {
	Model, Effort string
}

// Pinned is the effort the session's requests send at the top level, as
// pinned by its first turn: for a fork to take over (Config.Pinned).
func (s *Session) Pinned() Pinned {
	s.pin.mu.Lock()
	defer s.pin.mu.Unlock()
	return Pinned{Model: s.pin.model, Effort: s.pin.effort}
}

// pinned starts the pin as p says.
func (p *effortPin) pinned(to Pinned) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.model, p.effort = to.Model, to.Effort
}

// WithSettings is c with st in force: a session started with it runs with
// st, as if it had been set to it. A fork of a session open in the
// process runs with that session's settings so.
func (c Config) WithSettings(st Settings) Config { return c.withSettings(st) }
