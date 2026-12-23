package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/ids"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 39: kcodex exec resume goes on with a session written down
// before (Lesson 38), as codex exec resume does: the session its id
// names, or with -last the one that ran last where exec runs now, of the
// provider it runs with (-all: wherever it ran). Its file is read back,
// with its writer lock: another kcodex writing it, exec stops at once.
// The turn runs where the session last ran, the model reads all that was
// said, and the lines go on at the end of the same file.
//
// Which settings: this run's model, effort, provider and the rest of its
// config, as for a new session; the service tier and the reasoning
// summary the file last wrote, if it wrote any; Daybreak off unless -c
// daybreak= says so for this run. Codex keeps each thread's Daybreak
// choice in its state database, which kcodex has yet to have.

// findSession is the file of the session exec resume goes on with: the
// one id names, or with last the one -last picks. "" with last if there
// is none: exec then starts a new session, as codex exec resume --last
// does. An id there is no file of is an error, in Codex's words.
func findSession(dir, id string, last, all bool, provider string) (string, error) {
	if last {
		cwd := ""
		if !all {
			wd, err := os.Getwd()
			if err != nil {
				return "", err
			}
			cwd = wd
		}
		return rollout.Latest(dir, cwd, provider)
	}
	if !ids.Valid(id) {
		return "", fmt.Errorf("exec resume: %q is no session id: the header of each run gives it", id)
	}
	path, err := rollout.Find(dir, id)
	if err == nil && path == "" {
		err = fmt.Errorf("no rollout found for thread id %s", id)
	}
	return path, err
}

// openSession finds the session exec resume goes on with (findSession),
// below home, and reads it back with its writer lock (rollout.Open). nil,
// nil: -last found none.
func openSession(home, id string, last, all bool, provider string) (*rollout.Saved, error) {
	dir := filepath.Join(home, rollout.SubDir)
	path, err := findSession(dir, id, last, all, provider)
	if err != nil || path == "" {
		return nil, err
	}
	// Held by another kcodex: "thread … already has an active writer",
	// in Codex's words.
	return rollout.Open(path, rollout.LockDir(dir))
}

// resumeConfig is cfg, this run's, for a session going on from saved: the
// service tier and the reasoning summary the file last wrote, if it wrote
// any, and Daybreak only if this run's -c sets it.
func resumeConfig(cfg *config.Values, saved *rollout.Saved, overrides config.Overrides) {
	if st, ok := kc.SavedSettings(saved); ok {
		cfg.ServiceTier, cfg.ReasoningSummary = st.ServiceTier, st.Summary
	}
	cfg.Daybreak = cfg.Daybreak && slices.ContainsFunc(overrides, func(o config.Override) bool {
		return config.KeyPath(o.Path) == "daybreak"
	})
}
