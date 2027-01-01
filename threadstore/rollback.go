package threadstore

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
)

// Lesson 46: a session rolled back. Its last turns are dropped from its
// history: resumed, it goes on from the turn before them, as if they had
// never been. Codex's thread/revert: "Replace a paginated thread's
// durable history with the prefix before one turn. This only changes
// persisted conversation history. It does not revert local file
// changes." Nor does a rollback here: what the dropped turns' tools did
// to the files stays done.
//
// A store keeps the history the session is left with as it keeps a
// fork's: Local points at the lines it keeps, in a new file of the
// session, and leaves the old files as they are; Memory keeps a copy of
// them.
//
// What is dropped is conversation. The tools the session's host gave it are
// not: it keeps those it has now, though the turns dropped be older than
// they are (Lesson 67). A host that took a tool away does not want it back
// because the user went back three turns. Codex's thread/revert goes back to
// the tools of the line it cuts at (local/revert_thread.rs); its old
// rollback, a mark in the file, leaves the tools alone, as here.
//
// Nor is what they cost: the lines that say so go on in what the session is
// left with (spend.Dropped, Lesson 89). Nor which files they changed, for those
// stay changed (rollout.DroppedChanges, Lesson 109), nor who let what run
// (rollout.DroppedApprovals, Lesson 110).

// RollbackParams say which turns a rollback drops: the last Turns, or
// turn Before and every one after it. One of the two.
type RollbackParams struct {
	// ID is the session rolled back.
	ID string
	// Turns is how many turns are dropped, the last ones: 1, the last.
	// Each turn is counted once: one recovered has two task_started
	// (Lesson 40). Codex's legacy thread/rollback's numTurns.
	Turns int
	// Before is the turn the history is cut before: it and every turn
	// after it are dropped. Codex's thread/revert's beforeTurnId.
	Before string
}

// The errors of a RollbackParams that names no turns to drop.
var (
	// ErrRollbackBounds: Turns and Before both given, or neither, or
	// Turns below 0.
	ErrRollbackBounds = errors.New("threadstore: a rollback drops the last Turns turns, or those from Before on: one of the two")
	// ErrTooFewTurns: the session has fewer turns than Turns.
	ErrTooFewTurns = errors.New("threadstore: the session has fewer turns")
	// ErrChanged: the session's file changed while it was being rolled
	// back: another process wrote it, or rolled it back. Codex's words:
	// "thread {id} changed while it was being reverted".
	ErrChanged = errors.New("changed while it was being rolled back")
)

// RollbackCut is how many of lines, a session's history from its first
// line on, a rollback by p keeps: those before the first task_started of
// the first turn it drops. ErrNoTurn if there is no turn Before.
func RollbackCut(lines []rollout.Line, p RollbackParams) (int, error) {
	if p.Turns < 0 || (p.Turns > 0) == (p.Before != "") {
		return 0, ErrRollbackBounds
	}
	if p.Before != "" {
		return Cut(lines, ForkParams{Before: p.Before})
	}
	starts := TurnStarts(lines)
	if p.Turns > len(starts) {
		return 0, fmt.Errorf("%w: %d to drop, it has %d", ErrTooFewTurns, p.Turns, len(starts))
	}
	return starts[len(starts)-p.Turns].At, nil
}

// TurnStart is where a turn starts in a session's lines: At, the index of
// its first task_started.
type TurnStart struct {
	ID string
	At int
}

// TurnStarts are the turns of lines, each once, in the order they start:
// a turn recovered has a second task_started (Lesson 40), which starts
// no other turn.
func TurnStarts(lines []rollout.Line) []TurnStart {
	var starts []TurnStart
	seen := map[string]bool{}
	for i, l := range lines {
		if id, ok := startOf(l); ok && !seen[id] {
			seen[id] = true
			starts = append(starts, TurnStart{id, i})
		}
	}
	return starts
}

// base is where a file that keeps the first n of lines points: just past
// the last of them. If that is the first line of a file, its
// session_meta, the history goes on past the file before it, which the
// new file points at instead. Codex the same: "if the boundary is the
// first item of a segment, point at the end of the previous segment"
// (history_base_at_boundary).
func base(lines []rollout.Line, n int) rollout.HistoryPosition {
	for n > 1 && lines[n-1].Type == rollout.SessionMetaLine && lines[n-1].File != lines[n-2].File {
		n--
	}
	return rollout.After(lines[n-1])
}

// Rollback drops the turns p says from session p.ID's history (RollbackCut)
// and reads back what it is left with, as Load does. The session's files
// stay as they are: a new one is written, whose first line points at the
// lines kept (rollout.HistoryBase), and which is the session's from then
// on, the newest of its files (rollout.Current). A fork that points at
// an old one still has all it took. Codex's local revert_thread: "Old
// rollouts stay intact. The new file references the retained prefix".
//
// No writer may hold the session: rollout.ErrLocked. Close it first, as
// Codex asks: "Callers must close the thread's live writer first". It
// holds the lifecycle lock exclusively, then the writer lock, so that no
// fork, archive or delete runs meanwhile; then, in this order:
//
//  1. the note of a turn it suspended (Lesson 40) is taken: that turn
//     was its last, and is dropped. Before anything else, so that no note
//     is left of a turn whose number the next turn may take again;
//  2. the new file is written whole, under another name (rollout.Stage);
//  3. the index, if there is one, is moved on to the new file, if it is
//     still of the file read (state's Repoint): else ErrChanged, and the
//     new file is removed. With an index, this is when the rollback is
//     done, as Codex's is when its database's pointer moves;
//  4. the new file is renamed to its name: without an index, this is when
//     it is done; with one, whoever reads the row before it does the
//     rename (rollout.Settle), and Rollback finds it done.
//
// Stopped anywhere, a crash say, the session is as it was or rolled
// back, nothing in between. A reader that comes in between steps 3 and 4
// finds the session rolled back, not as it was: else, the rename done
// after it, the index and the files would not agree.
//
// ErrNotFound if there is no session p.ID, or it is archived.
func (l *Local) Rollback(p RollbackParams) (*rollout.Saved, error) {
	if p.Turns < 0 || (p.Turns > 0) == (p.Before != "") {
		return nil, ErrRollbackBounds
	}
	life, err := rollout.HoldLifecycle(l.locks, true)
	if err != nil {
		return nil, err
	}
	defer life.Release()
	lock, err := rollout.Lock(l.locks, p.ID)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	path, err := l.find(p.ID)
	if err != nil {
		return nil, err
	}
	src, err := rollout.LoadHistory(path, l.dir)
	if err != nil {
		return nil, err
	}
	n, err := RollbackCut(src.Lines, p)
	if err != nil {
		return nil, err
	}
	if _, _, err := rollout.TakeSuspended(rollout.SuspendedDir(l.dir), p.ID); err != nil {
		return nil, fmt.Errorf("threadstore: rollback %s: %w", p.ID, err)
	}
	if err := rollbackStep("read"); err != nil {
		return nil, err
	}
	meta := src.Meta // the file's own first line: whose session, since when
	b := base(src.Lines, n)
	meta.HistoryBase = &b
	meta.SetDynamicTools(src.HostTools()) // Lesson 67
	opts := l.options()
	opts.FileID = newerFileID(path)
	staged, err := rollout.Stage(l.dir, meta, opts, kept(p.ID, src.Lines, n)...)
	if err != nil {
		return nil, err
	}
	if !rollout.Newer(staged.Path, path) { // the clock went back
		return nil, errors.Join(fmt.Errorf("threadstore: rollback %s: the new file %s is not newer than %s", p.ID, staged.Path, path), staged.Discard())
	}
	if err := rollbackStep("staged"); err != nil {
		return nil, err
	}
	if l.index != nil {
		moved, err := l.index.Repoint(p.ID, path, staged.Path, staged.Temp)
		if err == nil && !moved {
			err = fmt.Errorf("threadstore: thread %s %w", p.ID, ErrChanged)
		}
		if err != nil {
			return nil, errors.Join(err, staged.Discard())
		}
	}
	if err := rollbackStep("repointed"); err != nil {
		return nil, err
	}
	if err := staged.Commit(); err != nil {
		return nil, errors.Join(fmt.Errorf("threadstore: rollback %s: %w", p.ID, err), staged.Discard())
	}
	return rollout.LoadHistory(staged.Path, l.dir)
}

// newerFileID is an id for a file newer than the one at path. Ids made in
// the same millisecond sort at random, so an id that does not sort after
// path's is made again a millisecond later. After a few tries the clock
// went back: the id is no newer, and Rollback says so.
func newerFileID(path string) string {
	old, id := rollout.FileIDFromPath(path), ids.NewV7()
	for try := 0; id <= old && try < 5; try++ {
		time.Sleep(time.Millisecond)
		id = ids.NewV7()
	}
	return id
}

// rollbackStep is called after each step of Local.Rollback, by its name:
// "read", the history read and the note taken; "staged", the new file
// written under its other name; "repointed", the index moved on to it,
// the file not renamed yet. An error stops Rollback there, as a crash
// would. A test sets it.
var rollbackStep = func(string) error { return nil }

// Rollback drops the turns p says from session p.ID's lines, and reads
// back what it is left with. The lines kept are copied: a reader that
// has the old ones still has them all. The session is touched: now is
// when it was last written to, as a Local's new file is.
func (m *Memory) Rollback(p RollbackParams) (*rollout.Saved, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[p.ID]
	if s == nil || s.archived {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, p.ID)
	}
	if s.writing {
		return nil, fmt.Errorf("thread %s %w", p.ID, rollout.ErrLocked)
	}
	n, err := RollbackCut(s.lines, p)
	if err != nil {
		return nil, err
	}
	ts := saved(p.ID, s.lines).HostTools()
	more := kept(p.ID, s.lines, n)
	dropped := s.lines[n:]
	s.lines = slices.Clone(s.lines[:n])
	s.touched = m.now()
	if slices.ContainsFunc(dropped, func(l rollout.Line) bool { return l.Type == rollout.DynamicToolsLine }) {
		// There is no new first line to say what tools it has: a line at
		// the end does. Lesson 67.
		more = append(more, rollout.ToolsReplaced(p.ID, ts))
	}
	for i, it := range more {
		payload, err := rollout.Payload(it.Payload)
		if err != nil {
			return nil, err
		}
		s.lines = append(s.lines, rollout.Line{Timestamp: rollout.Stamp(s.touched), Ordinal: uint64(n + i), Type: it.Type, Payload: payload})
	}
	return saved(p.ID, s.lines), nil
}

// kept are the lines that keep what goes back with no conversation, of the lines of
// session id from the n-th on, which a rollback drops: what they cost, which files
// they changed, and who let what run.
func kept(id string, lines []rollout.Line, n int) []rollout.Item {
	return slices.Concat(spend.Dropped(id, lines, n), rollout.DroppedChanges(lines[n:]), rollout.DroppedApprovals(lines, n))
}
