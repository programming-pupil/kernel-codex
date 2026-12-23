// Package threadstore is where sessions are kept. Lesson 43 adds it: a
// session writes itself down through a Thread, and opens, resumes and
// reads back through a Store, and knows nothing of what is behind them,
// files on this machine or the memory of this process. kcodex's
// counterpart of Codex's thread-store crate: "the storage boundary for
// Codex threads", its ThreadStore trait and its LiveThread, "the
// preferred API for active session persistence".
//
// Two stores are here: Local keeps each session in its file, as Lessons
// 38–42 wrote and read them, with the index of the sessions if it is
// given one; Memory keeps them in memory, for tests and for programs that
// keep nothing. Both hold a session the same way: the lines of its file,
// rollout.Line, the first one its session_meta, whatever holds them. Codex
// passes RolloutItem across its boundary the same way, to its in-memory
// store too: the line is the contract, the file is the local store's own
// business.
//
// The package storetest checks that a Store behaves as one: each of the
// two passes it.
package threadstore

import (
	"errors"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Thread is a session's writer, while it runs: all a session needs of
// where it is kept. Codex's LiveThread: "session code should only need
// this handle for the active thread". *rollout.Recorder is one.
//
// The rules are the Recorder's (Lesson 38): Append takes lines in their
// order; before Persist they wait in memory, and a session that never
// persists leaves nothing behind; from Persist on, each Append keeps them
// before it returns. Flush keeps what still waits, Close keeps it and
// lets go of the writer. An error says the lines are not kept yet: they
// wait, and the next call tries again.
type Thread interface {
	Append(items ...rollout.Item) error
	Persist() error
	Flush() error
	Close() error
	// Path is the file the session is written to: "" if the store keeps
	// no file of it. Codex hands out the local path only by asking the
	// store whether it is its local one (local_rollout_path: "Remote
	// stores do not expose rollout files, so they return Ok(None)").
	Path() string
}

// Store keeps sessions: each under its id, as the lines of its file.
// Codex's ThreadStore has 65 methods: these are the ones each of its
// stores has, to start, resume and read back a thread (create_thread,
// resume_thread, load_history); the rest, more than half of them, have a
// body in the trait that says "Unsupported", for a store to fill in if it
// can. kcodex asks for more the Go way: a smaller interface a store may
// also have (TurnLister), checked as it is used.
type Store interface {
	// Create is the writer of a new session, whose first line says meta:
	// nothing is kept of it until Persist. meta.ID is the session's id.
	Create(meta rollout.SessionMeta) (Thread, error)
	// Resume opens session id to go on with it: its writer first, held
	// by the Thread returned until Close, then what is kept of it, read
	// back; the Thread writes on after it. ErrNotFound if the store has
	// no session id; rollout.ErrLocked if another writer holds it. Codex
	// takes the writer before it reads the same way: "Implementations
	// must include writes committed before acquisition in the returned
	// context" (resume_thread).
	Resume(id string) (*rollout.Saved, Thread, error)
	// Load reads session id back: all that is kept of it, with no
	// writer. ErrNotFound if the store has no session id.
	Load(id string) (*rollout.Saved, error)
	// List is a page of the sessions it keeps, newest first. Codex's
	// list_threads, which each of its stores has. Lesson 44.
	List(p ListParams) (*ThreadPage, error)
	// SetName names session id name: listed with it, found by it. The
	// spaces around name are dropped; nothing left is an error.
	// ErrNotFound if the store has no session id. Codex's
	// update_thread_metadata, with a name: each of its stores has it.
	SetName(id, name string) error
	// Archive puts session id out of the way: listed only among the
	// archived (ListParams.Archived), not resumed nor read back until
	// Unarchive. ErrNotFound if the store has no session id, or it is
	// archived already; rollout.ErrLocked if a writer holds it. Codex's
	// archive_thread.
	Archive(id string) error
	// Unarchive brings archived session id back, as if just written to:
	// first in a list by UpdatedAt. ErrNotFound if it has no archived
	// session id. Codex's unarchive_thread.
	Unarchive(id string) error
	// Delete removes session id, archived or not, for good: all that is
	// kept of it, and of it alone. ErrNotFound if the store has none of
	// it; rollout.ErrLocked if a writer holds it; ErrReferenced if a fork
	// points at it (Lesson 45). Codex's delete_thread.
	Delete(id string) error
	// Fork starts a new session, p.Meta.ID, from session p.ID's history,
	// up to where p says (Cut), and writes it at once: the Thread
	// returned is persisted. The Saved is the new session read back,
	// its history first. ErrNotFound if the store has no session p.ID,
	// or it is archived. Codex's thread/fork: its store's prepare_fork,
	// then create_thread with the history. Lesson 45.
	Fork(p ForkParams) (*rollout.Saved, Thread, error)
	// Rollback drops the turns p says from session p.ID's history, the
	// last ones (RollbackCut), and reads back what it is left with: the
	// session goes on from there. What else is kept of it stays: a fork
	// of it keeps all it took. ErrNotFound if the store has no session
	// p.ID, or it is archived; rollout.ErrLocked if a writer holds it.
	// Codex's thread/revert: its store's revert_thread. Lesson 46.
	Rollback(p RollbackParams) (*rollout.Saved, error)
}

// ErrNotFound: the store has no such session. Codex's ThreadNotFound.
var ErrNotFound = errors.New("threadstore: no such session")

// ErrReferenced: the session is not deleted, a fork points at its file
// (Lesson 45). Codex's words: "cannot delete thread {id}: forked history
// still references it".
var ErrReferenced = errors.New("forked history still references it")
