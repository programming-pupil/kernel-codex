package kcodex

import (
	"context"
	"errors"

	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
)

// Resume opens again the session saved is the file of, to go on from it.
// Read it back with its writer lock (rollout.Open): no one else writes it
// then. Its id, its history and its turn ids come back (session.Restore);
// a call the file left without its output, the process killed while it
// ran, is answered "aborted", for the model only. Its lines go on at the
// end of the same file, and the session holds the writer lock until
// Close. Resume fails only without a file: then saved still holds the
// lock, for its caller to Release.
//
// The settings are the Agent's: the caller picks them, starting with the
// working directory (Config.Cwd). kcodex exec resume runs where the
// session last ran (Saved.Cwd), on the model of this run's config; the
// first turn on another model than the last one written starts with a
// warning. Codex's thread/resume. Lesson 39.
//
// The Agent keeps track of the session, as of one Start opened (Session).
// Lesson 41.
func (a *Agent) Resume(ctx context.Context, saved *rollout.Saved) (*Session, error) {
	if saved == nil {
		return nil, errors.New("kcodex: Resume: no session to go on with")
	}
	var opts rollout.Options
	if a.sessionsDir != "" { // the lock, if Open took none (Lesson 38's folder)
		opts.LockDir = rollout.LockDir(a.sessionsDir)
	}
	rec, err := rollout.Resume(saved, opts)
	if err != nil {
		return nil, err
	}
	cfg := a.cfg
	cfg.Restored, cfg.Rollout = session.Restore(saved), rec
	s := a.start(ctx, cfg)
	a.add(s)
	return s, nil
}

// SavedSettings are the settings saved's file last wrote
// (thread_settings_applied), if it wrote any: what the session last ran
// with, or was last set to. kcodex exec resume takes the service tier and
// the reasoning summary from them, as codex exec resume does. Lesson 39.
func SavedSettings(saved *rollout.Saved) (Settings, bool) {
	return session.Restore(saved).Settings()
}
