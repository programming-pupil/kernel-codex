package threadstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 45: a session forked from another. The new session starts with
// the other's history, all of it or up to a turn, and goes on on its own:
// what either writes after is the other's no more. Codex's thread/fork,
// its ThreadStore's prepare_fork and create_thread with fork history.
//
// A store can keep the history it starts with two ways: copy the lines
// into the new session, or point at the other session's, which are never
// written over (rollout.HistoryBase). Local points, unless asked to copy;
// Memory copies, as it has no file to point into. Codex the same: its
// local store forks a paginated thread by reference (Referenced), any
// other by copy (Copied).

// ForkParams say what a fork takes of a session.
type ForkParams struct {
	// ID is the session forked from.
	ID string
	// Meta is the new session's first line: its id first. Fork sets
	// ForkedFromID, HistoryBase if it points, and DynamicTools, the other
	// session's: the history has calls to them (Lesson 66). Those are the
	// ones it has now (rollout.Saved.HostTools), however far back the fork
	// takes its history from: which tools there are is the host's to say,
	// and no part of the conversation. Codex takes those of the time the
	// history is cut at, and a tool the host took away since is back in
	// the fork (session/mod.rs). Lesson 67.
	Meta rollout.SessionMeta
	// Through takes the session up to the end of turn Through, the line
	// that ended it; Before, up to the start of turn Before, its
	// task_started left out. Neither: all of it, as far as it is
	// written. Codex's ForkBoundary: ThroughTurn (thread/fork's
	// lastTurnId), BeforeTurn (beforeTurnId), Latest.
	Through, Before string
	// Copy copies the lines into the new session even where the store
	// could point at them.
	Copy bool
}

// The errors of a ForkParams that names no place in the session.
var (
	// ErrNoTurn: the session has no turn of that id.
	ErrNoTurn = errors.New("threadstore: no such turn")
	// ErrTurnInProgress: Through names a turn that has not ended: a fork
	// through it would end in its middle. Codex's words: "lastTurnId
	// '{turn_id}' identifies an in-progress turn".
	ErrTurnInProgress = errors.New("threadstore: the turn is in progress")
	// ErrBothBounds: Through and Before both given. Codex's:
	// "`beforeTurnId` cannot be combined with `lastTurnId`".
	ErrBothBounds = errors.New("threadstore: a fork takes Through or Before, not both")
)

// Cut is how many of lines, a session's history from its first line on,
// a fork by p takes. Through: up to the last line that ended the last
// turn of that id, which must have ended (ErrTurnInProgress); Before:
// the lines before the first turn of that id starts. ErrNoTurn if there
// is no turn of that id.
func Cut(lines []rollout.Line, p ForkParams) (int, error) {
	switch {
	case p.Through != "" && p.Before != "":
		return 0, ErrBothBounds
	case p.Before != "":
		for i, l := range lines {
			if id, ok := startOf(l); ok && id == p.Before {
				return i, nil
			}
		}
		return 0, fmt.Errorf("%w: %s", ErrNoTurn, p.Before)
	case p.Through != "":
		start := -1
		for i, l := range slices.Backward(lines) {
			if id, ok := startOf(l); ok && id == p.Through {
				start = i
				break
			}
		}
		if start < 0 {
			return 0, fmt.Errorf("%w: %s", ErrNoTurn, p.Through)
		}
		end := -1 // the last line that ended it, before the next turn starts
		for i := start + 1; i < len(lines); i++ {
			if _, ok := startOf(lines[i]); ok {
				break
			}
			if ends(lines[i]) {
				end = i
			}
		}
		if end < 0 {
			return 0, fmt.Errorf("%w: %s", ErrTurnInProgress, p.Through)
		}
		return end + 1, nil
	}
	return len(lines), nil
}

// ends: l is a task_complete or a turn_aborted, a line that ends a turn.
func ends(l rollout.Line) bool {
	if l.Type != rollout.EventMsgLine {
		return false
	}
	var ev event
	return json.Unmarshal(l.Payload, &ev) == nil && (ev.Type == "task_complete" || ev.Type == "turn_aborted")
}

// Fork starts session p.Meta.ID from session p.ID's history, up to where
// p says (Cut): pointing at the file's lines (rollout.HistoryBase), or
// copying them if p.Copy. The new file is written at once, its first
// line and, if copied, the lines after it: the Thread returned is
// persisted, and writes on after them. The Saved is the new session's
// history, as LoadHistory would read it back: the first Inherited lines
// are the other file's, as read already, not read again. The other
// session's name, if it has one, is the new one's too; Codex names a
// fork the same way (update_thread_metadata with the source's name).
//
// The other session's file is read without its writer lock: a writer may
// be adding lines meanwhile, and the fork takes those written whole by
// then, as Load does. The lines it points at stay what they are: the
// file is only ever appended to. And the file stays: from before it is
// read until the fork's own is written, which says it points at it, the
// fork holds the lifecycle lock shared (rollout.HoldLifecycle), and
// Delete, which takes it exclusively, waits; then it sees the fork, and
// does not delete what it points at. ErrNotFound if there is no session
// p.ID, or it is archived.
func (l *Local) Fork(p ForkParams) (*rollout.Saved, Thread, error) {
	life, err := rollout.HoldLifecycle(l.locks, false)
	if err != nil {
		return nil, nil, err
	}
	defer life.Release()
	path, err := l.find(p.ID)
	if err != nil {
		return nil, nil, err
	}
	src, err := rollout.LoadHistory(path, l.dir)
	if err != nil {
		return nil, nil, err
	}
	if err := forkStep("read"); err != nil {
		return nil, nil, err
	}
	n, err := Cut(src.Lines, p)
	if err != nil {
		return nil, nil, err
	}
	taken := src.Lines[:n]
	meta := p.Meta
	meta.ForkedFromID, meta.HistoryBase = p.ID, nil
	meta.SetDynamicTools(src.HostTools())
	meta.BaseInstructions = src.Meta.BaseInstructions // Lesson 78
	meta.HandedOff = src.Meta.HandedOff               // Lesson 109
	meta.AddToolOutputs(src.Meta.OutputFolders()...)  // Lesson 92
	if !p.Copy && n > 0 {
		base := rollout.After(taken[n-1])
		meta.HistoryBase = &base
	}
	rec, err := rollout.New(l.dir, meta, l.options())
	if err != nil {
		return nil, nil, err
	}
	var own []rollout.Item
	if p.Copy {
		own = items(taken)
	}
	if err := rec.Append(append(own, rollout.DroppedChanges(src.Lines[n:])...)...); err != nil { // Lesson 109
		rec.Close()
		return nil, nil, err
	}
	if err := rec.Persist(); err != nil {
		rec.Close()
		return nil, nil, err
	}
	if err := l.copyName(p.ID, meta.ID); err != nil {
		rec.Close()
		return nil, nil, err
	}
	// Read back: a copy, from its file; a fork that points, its own
	// lines from its file, after those it took, read already.
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		rec.Close()
		return nil, nil, err
	}
	if meta.HistoryBase != nil {
		saved.Lines = append(slices.Clone(taken), saved.Lines...)
		saved.Inherited = n
	}
	return saved, rec, nil
}

// forkStep is called after each step of Local.Fork, by its name: "read",
// the history it takes read, its own file not written yet. An error stops
// Fork there. A test sets it.
var forkStep = func(string) error { return nil }

// copyName names session to as session from is named, if it is.
func (l *Local) copyName(from, to string) error {
	names, err := rollout.Names(l.dir)
	if err != nil {
		return err
	}
	if name := names[from]; name != "" {
		return rollout.AppendName(l.dir, to, name, l.clock())
	}
	return nil
}

// items are lines, to be written again: their type and payload, as read.
func items(lines []rollout.Line) []rollout.Item {
	its := make([]rollout.Item, len(lines))
	for i, l := range lines {
		its[i] = rollout.Item{Type: l.Type, Payload: l.Payload}
	}
	return its
}

// Fork starts session p.Meta.ID with a copy of session p.ID's lines, up
// to where p says: Memory has no file to point into. The new session is
// kept at once, and the Thread returned writes on after its lines.
func (m *Memory) Fork(p ForkParams) (*rollout.Saved, Thread, error) {
	src, err := m.Load(p.ID)
	if err != nil {
		return nil, nil, err
	}
	n, err := Cut(src.Lines, p)
	if err != nil {
		return nil, nil, err
	}
	meta := p.Meta
	meta.ForkedFromID, meta.HistoryBase = p.ID, nil
	meta.SetDynamicTools(src.HostTools())
	meta.BaseInstructions = src.Meta.BaseInstructions // Lesson 78
	meta.HandedOff = src.Meta.HandedOff               // Lesson 109
	meta.AddToolOutputs(src.Meta.OutputFolders()...)  // Lesson 92
	th, err := m.Create(meta)
	if err != nil {
		return nil, nil, err
	}
	t := th.(*memThread)
	if err := t.Append(append(items(src.Lines[:n]), rollout.DroppedChanges(src.Lines[n:])...)...); err != nil {
		return nil, nil, err
	}
	if err := t.Persist(); err != nil {
		t.Close()
		return nil, nil, err
	}
	m.mu.Lock()
	if s := m.sessions[p.ID]; s != nil {
		m.sessions[meta.ID].name = s.name
	}
	m.mu.Unlock()
	saved, err := m.Load(meta.ID)
	if err != nil {
		t.Close()
		return nil, nil, err
	}
	return saved, t, nil
}
