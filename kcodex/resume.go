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
// warning. Codex's thread/resume. Lesson 39. The tools the session's host
// gave it last are the file's: the session has them again
// (Session.DynamicTools), and Config.RunDynamicTool runs them; without
// one, it has not, and its first turn says so. Lessons 66 and 67.
//
// The Agent keeps track of the session, as of one Start opened (Session).
// If it has the session open already, Resume returns it, and lets go of
// saved's lock, if any: the caller read saved while it was open, with no
// lock (rollout.Load), and what it read is the session's own file. If it
// is open writing another file, Resume returns an error. Codex refuses
// the same way: "already running with a different rollout path". Lesson
// 41.
func (a *Agent) Resume(ctx context.Context, saved *rollout.Saved) (*Session, error) {
	if saved == nil {
		return nil, errors.New("kcodex: Resume: no session to go on with")
	}
	return a.open(ctx, saved.Meta.ID, saved, func() (*Session, error) { return a.resume(ctx, saved) })
}

// resume opens a session from saved, as Resume says.
func (a *Agent) resume(ctx context.Context, saved *rollout.Saved) (*Session, error) {
	// The index reads what it writes (Lesson 42).
	opts := rollout.Options{Written: a.written()}
	if a.sessionsDir != "" { // the lock, if Open took none (Lesson 38's folder)
		opts.LockDir = rollout.LockDir(a.sessionsDir)
	}
	rec, err := rollout.Resume(saved, opts)
	if err != nil {
		return nil, err
	}
	return a.goOn(ctx, a.cfg, saved, session.Restore(saved), rec), nil
}

// SavedSettings are the settings saved's file last wrote
// (thread_settings_applied), if it wrote any: what the session last ran
// with, or was last set to. kcodex exec resume takes the service tier and
// the reasoning summary from them, as codex exec resume does. Lesson 39.
func SavedSettings(saved *rollout.Saved) (Settings, bool) {
	return session.Restore(saved).Settings()
}

// SavedPermissions is the name of the permissions that saved's session went by last, "" if it had none: for
// who goes on with it to have the same hold (Config.Permissions). Lesson 119.
func SavedPermissions(saved *rollout.Saved) string { return session.Restore(saved).Permissions() }
