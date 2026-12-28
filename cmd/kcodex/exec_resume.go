package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/ids"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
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
// choice in its state database, and only there. kcodex's index of the
// sessions (Lesson 42) holds only what their files say: it can be built
// again from them.
//
// Lesson 42: exec finds the session by the index of the sessions
// (openIndex), as codex exec resume does by its state database: the file
// the index names is checked, and the index put right if it is wrong.

// findSession is the file of the session exec resume goes on with, or
// exec fork forks (cmd, "exec resume" or "exec fork", says which): the
// one id names (or the one named id: byName), or with last the one -last
// picks. "" with last if there
// is none: exec then starts a new session, as codex exec resume --last
// does. An id there is no file of is an error, in Codex's words.
//
// By index, if not nil; else by the files in dir, the sessions folder.
func findSession(cmd, dir string, index *state.Index, id string, last, all bool, provider string) (string, error) {
	if last {
		cwd := ""
		if !all {
			wd, err := os.Getwd()
			if err != nil {
				return "", err
			}
			cwd = wd
		}
		if index != nil {
			return index.Latest(cwd, provider)
		}
		return rollout.Latest(dir, cwd, provider)
	}
	if !ids.Valid(id) {
		return byName(cmd, dir, index, id, all)
	}
	var path string
	var err error
	if index != nil {
		path, err = index.Find(id)
	} else {
		path, err = rollout.Find(dir, id)
	}
	if err == nil && path == "" {
		err = fmt.Errorf("no rollout found for thread id %s", id)
		if cmd == "exec fork" { // Codex's words for each (exec/src/lib.rs)
			err = fmt.Errorf("%s: %s", "Session not found", id) // capitalized, as Codex says it
		}
	}
	return path, err
}

// byName is the file of the session named name (Lesson 44), as codex exec
// resume finds one: of those named that, the one written to last, which
// last ran here (all: wherever it ran). Codex looks in its database for a
// thread of that title, then in session_index.jsonl, then through its
// list; kcodex lists the sessions named that, as the names file says,
// with the index's rows. None is an error: Codex starts a new session,
// as for -last; a name mistyped would start one with no word said.
func byName(cmd, dir string, index *state.Index, name string, all bool) (string, error) {
	cwd, where := "", "anywhere"
	if !all {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		cwd, where = wd, "here (-all: anywhere)"
	}
	store, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: index})
	if err != nil {
		return "", err
	}
	page, err := store.List(threadstore.ListParams{Name: name, Cwd: cwd, Sort: threadstore.UpdatedAt, PageSize: 1})
	if err != nil {
		return "", err
	}
	if len(page.Items) == 0 {
		return "", fmt.Errorf("%s: %q is no session id, and no session that ran %s is named that: "+
			"the header of each run gives the id; kcodex sessions list, the names", cmd, name, where)
	}
	return page.Items[0].Path, nil
}

// openSession finds the session exec resume goes on with (findSession),
// below home, and reads it back with its writer lock (rollout.Open), and
// a fork's history it points at first (rollout.OpenHistory, Lesson 45).
// nil, nil: -last found none.
func openSession(home string, index *state.Index, id string, last, all bool, provider string) (*rollout.Saved, error) {
	dir := filepath.Join(home, rollout.SubDir)
	path, err := findSession("exec resume", dir, index, id, last, all, provider)
	if err != nil || path == "" {
		return nil, err
	}
	// Held by another kcodex: "thread … already has an active writer",
	// in Codex's words.
	return rollout.OpenHistory(path, rollout.LockDir(dir), dir)
}

// keepsInstructions tells the user that mine, the text of this run's
// model_instructions_file, is not what the session goes on with: one resumed
// or forked keeps the instructions it started with. They are the first
// message of its history, and others in their place would have the server
// read all of it anew (Lesson 77); and the model did what it did so far by
// the old ones. Codex goes by the config, where that has any, and only else
// by the file (Session's base_instructions, core/src/session/mod.rs): its
// history does not hold them. Lesson 78.
func keepsInstructions(sess *kc.Session, mine string, stderr io.Writer) {
	if mine == "" {
		return
	}
	if told := sess.Instructions(); told == nil || told.Text != mine {
		fmt.Fprintln(stderr, "kcodex: warning: model_instructions_file is for new sessions: this one goes on with the instructions it started with")
	}
}

// openIndex opens the index of the sessions in dir, the sessions folder
// (state.Open): exec resume finds the session by it, and the session
// keeps it up to date (kcodex.Config.Index). One it cannot read is moved
// aside and built again from the session files, and exec says so, as
// Codex does when it finds its database damaged. nil if there is none to
// open: exec goes on without, finding sessions by their files, as codex
// exec does without its database. Lesson 42.
func openIndex(dir string, stderr io.Writer) *state.Index {
	x, o, err := state.Open(dir)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex: warning: no index of the sessions:", err)
		return nil
	}
	if o.Backup != "" {
		fmt.Fprintf(stderr, "kcodex: warning: the index of the sessions could not be read: moved it to %s, built it again from the session files\n", o.Backup)
	}
	return x
}

// resumeConfig is cfg, this run's, for a session going on from saved: the
// service tier and the reasoning summary the file last wrote, if it wrote
// any, and Daybreak only if this run's -c sets it.
func resumeConfig(cfg *config.Values, saved *rollout.Saved, overrides config.Overrides) {
	if st, ok := kc.SavedSettings(saved); ok {
		cfg.ServiceTier, cfg.ReasoningSummary = st.ServiceTier, st.Summary
	}
	forkConfig(cfg, overrides)
}

// forkConfig is cfg, this run's, for a session forked from another (Lesson
// 45), or going on from it: Daybreak only if this run's -c sets it.
func forkConfig(cfg *config.Values, overrides config.Overrides) {
	cfg.Daybreak = cfg.Daybreak && slices.ContainsFunc(overrides, func(o config.Override) bool {
		return config.KeyPath(o.Path) == "daybreak"
	})
}
