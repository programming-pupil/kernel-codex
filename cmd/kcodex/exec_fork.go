package main

import (
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 45: kcodex exec fork starts a new session from one written down
// before, as codex exec fork does: by its id, or its name, wherever it
// ran; with no prompt, it only forks, and says the new session's id. The
// new one runs here, with this run's settings: Codex's exec fork sends
// its own model, provider, working directory and approval policy along
// with thread/fork. kcodex adds -copy, -through and -before, which
// Codex's app-server takes (thread/fork's lastTurnId, beforeTurnId), and
// its exec does not.

// forkSource is the session exec fork forks: its id, and for an
// ephemeral fork, its history, read back.
type forkSource struct {
	id    string
	saved *rollout.Saved
	// dir and path are where the session's file is.
	dir, path string
	// outputs is where it saved the outputs its history speaks of (Lesson 92).
	outputs string
}

// findForkSource finds the session named by id or name below dir, the
// sessions folder, wherever it ran (findSession with all); for an
// ephemeral fork, it reads its history back too. Codex's words when there
// is none: "Session not found".
func findForkSource(dir string, index *state.Index, from, provider string, ephemeral bool) (*forkSource, error) {
	path, err := findSession("exec fork", dir, index, from, false, true, provider)
	if err != nil {
		return nil, err
	}
	src := &forkSource{id: rollout.IDFromPath(path), dir: dir, path: path}
	src.outputs = filepath.Join(filepath.Dir(dir), spill.SubDir, src.id)
	if ephemeral {
		if src.saved, err = rollout.LoadHistory(path, dir); err != nil {
			return nil, err
		}
	}
	return src, nil
}

// ran is the session forked, for what it went by: a fork goes by that too. Lesson 119.
func (src *forkSource) ran() (*rollout.Saved, error) {
	if src.saved != nil {
		return src.saved, nil
	}
	return rollout.LoadHistory(src.path, src.dir)
}

// memory is a store in memory holding the session forked: an ephemeral
// fork is forked there, copying its history, and nothing is written. The
// lines of a session rolled back come from more than one file, and here
// they are all its own: the tools its host gave it (Lesson 67) go into the
// first line, and the lines that replaced them are left out.
func (src *forkSource) memory() (*threadstore.Memory, error) {
	m := threadstore.NewMemory(nil)
	meta := src.saved.Meta
	meta.SetDynamicTools(src.saved.HostTools())
	meta.AddToolOutputs(src.outputs) // Lesson 92: this run has its own somewhere else
	th, err := m.Create(meta)
	if err != nil {
		return nil, err
	}
	var items []rollout.Item
	for _, l := range src.saved.Lines {
		if l.Type != rollout.SessionMetaLine && l.Type != rollout.DynamicToolsLine { // the first is Create's
			items = append(items, rollout.Item{Type: l.Type, Payload: l.Payload})
		}
	}
	if err := th.Append(items...); err != nil {
		return nil, err
	}
	if err := th.Persist(); err != nil {
		return nil, err
	}
	return m, th.Close()
}
