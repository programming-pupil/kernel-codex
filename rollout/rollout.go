// Package rollout writes a session down as it goes, so that it outlives
// the process that runs it: a file of its own, one JSON line for each
// thing worth keeping, appended in the order it happened. Lesson 38 adds
// it. It is kcodex's counterpart of Codex's rollout recorder
// (rollout/src/recorder.rs): the same place for the files, the same line
// format, written the same way. Lesson 39 reads a file back, and writes
// on at its end (resume.go).
//
// A file looks like this, one line each:
//
//	{"timestamp":"2026-12-23T08:00:00.000Z","ordinal":0,"type":"session_meta","payload":{"session_id":"…","id":"…",…}}
//	{"timestamp":"2026-12-23T08:00:00.001Z","ordinal":1,"type":"event_msg","payload":{"type":"task_started","turn_id":"1"}}
//	{"timestamp":"2026-12-23T08:00:00.001Z","ordinal":2,"type":"response_item","payload":{"type":"message","role":"user",…}}
//
// The first line says whose session it is. The rest are what the caller
// hands Append: the items of the conversation, the settings of each turn,
// and a few of its events.
package rollout

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/handoff"
)

// The kinds of line: the "type" of each. Codex's RolloutItem has these
// and more (token_usage_record, world_state, ...), for what kcodex has not
// built yet. DynamicToolsLine is in tools.go, CompactedLine in compacted.go.
const (
	// SessionMetaLine is the first line of every file: SessionMeta.
	SessionMetaLine = "session_meta"
	// ResponseItemLine is an item of the conversation, as the model reads
	// it: a message, a function call, its output, ...
	ResponseItemLine = "response_item"
	// TurnContextLine is the settings a turn runs with: its model, its
	// effort, ...
	TurnContextLine = "turn_context"
	// EventMsgLine is one of the events a client was sent, the few worth
	// keeping: the turn started, ended, was stopped, ...
	EventMsgLine = "event_msg"
)

// SubDir is where in the kcodex home the files go: Codex's
// SESSIONS_SUBDIR, under its home.
const SubDir = "sessions"

// SessionMeta is what the first line of a file says: whose session it is,
// and where it comes from. Codex's SessionMeta has these and more: the
// thread it was forked from, the base instructions, the git commit of the
// working directory, ...
type SessionMeta struct {
	// SessionID and ID are the session's id: a kcodex session is one
	// conversation, a thread, whose id is the session's too (Lesson 30).
	// Codex keeps the two apart for threads of the same session.
	SessionID string `json:"session_id"`
	ID        string `json:"id"`
	// ForkedFromID is the session this one was forked from, if it was
	// (Lesson 45): Codex's forked_from_id.
	ForkedFromID string `json:"forked_from_id,omitempty"`
	// Timestamp is when the session started, in UTC; New sets it if it
	// is "".
	Timestamp string `json:"timestamp"`
	// Cwd is where the session runs.
	Cwd string `json:"cwd"`
	// Originator is the program that runs it, as its requests name it
	// (Lesson 30): "kcodex". Codex's say codex_exec for codex exec.
	Originator string `json:"originator"`
	// CLIVersion is that program's version.
	CLIVersion string `json:"cli_version"`
	// Source says how it was started: "exec", "library", ...
	Source string `json:"source"`
	// ModelProvider is the id of the provider it asks: "openai", ...
	ModelProvider string `json:"model_provider,omitempty"`
	// BaseInstructions are what the session told the model of its work as
	// it started (Lesson 78); a session forked has those of the session it
	// was forked from. nil: it told it nothing, or the file is from before
	// kcodex wrote them down. Codex's base_instructions.
	BaseInstructions *BaseInstructions `json:"base_instructions,omitempty"`
	// HistoryBase, if set, is where this file's history starts: the
	// beginning of another session's file, up to there, comes before its
	// own lines (Lesson 45). Codex's history_base.
	HistoryBase *HistoryPosition `json:"history_base,omitempty"`
	// DynamicTools are the tools the session's host gave it as it started
	// (Lesson 66): the session resumed, or forked, has them again, though
	// the host is not there yet to say so. nil: none. A pointer, so that
	// two SessionMetas can be compared with ==. Codex's dynamic_tools.
	// The host may replace them later: Saved.HostTools (Lesson 67).
	DynamicTools *[]dynamic.Tool `json:"dynamic_tools,omitempty"`
	// ToolOutputs are the folders with the outputs the session's history may
	// speak of (package spill): its own, and those of the sessions it was forked
	// from, whose words it goes on from. A pointer, as DynamicTools is. nil: none
	// are saved. Codex saves none, and has no such field. Lesson 92.
	ToolOutputs *[]string `json:"tool_outputs,omitempty"`
	// HandedOff is what the session was opened with, from another one, for a job: all of it,
	// so it does not matter what becomes of that one. nil: it was not. The other one's file
	// says nothing of this session: two places that say the same come to say two things
	// (state.Row.HandedOffFrom finds it). Codex notes neither when a plan is carried out in a
	// fresh session, nor when its model opens a task. Lesson 109.
	HandedOff *handoff.Brief `json:"handed_off,omitempty"`
}

// Item is a line to write: its kind, and what it says, which Append
// encodes as it takes it.
type Item struct {
	Type    string
	Payload any
}

// Line is a line of a file, as it is written. Ordinal counts the lines of
// the file from 0, the first line's; Codex's paginated files, the default
// of its local store, number their lines the same way.
type Line struct {
	Timestamp string          `json:"timestamp"`
	Ordinal   uint64          `json:"ordinal"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	// File and End say where a line read back is, not written: the id
	// of the file it is in, its session's, and the byte offset just past
	// it there. A forked session's lines come from more than one file
	// (Lesson 45).
	File string `json:"-"`
	End  uint64 `json:"-"`
}

// At is when the line was written; zero if it does not say. Lesson 101.
func (l Line) At() time.Time {
	at, _ := time.Parse(time.RFC3339Nano, l.Timestamp)
	return at
}

// ErrClosed: the Recorder is closed.
var ErrClosed = errors.New("rollout: closed")

// Options are a Recorder's settings.
type Options struct {
	// Now tells the time: of the file's name, and of each line. nil:
	// time.Now. A test sets a clock of its own.
	Now func() time.Time
	// LockDir, if not "", is where the session's writer lock goes
	// (LockDir): the Recorder takes it before it makes the file, and
	// holds it until Close. "": no lock. Lesson 39.
	LockDir string
	// Written, if set, is called with the file's path each time all the
	// lines taken so far are in the file: once Persist, Flush or Close
	// succeeds, with a file there. It runs with none of the Recorder's
	// locks held: Append may write meanwhile. kcodex points it at its
	// index of the sessions (package state, Lesson 42), which reads what
	// was written from the file: never from memory, where lines wait
	// that may never be written.
	Written func(path string)
	// FileID, if not "" nor the session's id, is the id of the file New
	// makes, in its name after the session's: a later file of a session
	// rolled back (Lesson 46, FileIDFromPath).
	FileID string
}

// Recorder writes the file of one session. It is safe for concurrent use:
// the lines go in the order the calls come in, each whole.
//
// A new session has no file yet: New works out its path, and holds the
// first line. What Append takes waits in memory until Persist: a session
// that never got as far as a turn leaves no file behind. Codex defers the
// file the same way (deferred_creation), until the first input of a turn
// is recorded.
//
// From Persist on, each Append writes before it returns: what the caller
// goes on to tell anyone is in the file by then. A line goes in with one
// write, to a file opened for appending.
//
// A write that fails loses nothing: what was not written stays in memory.
// The Recorder closes the file, opens it again, and writes it all once
// more; if that fails too, the call returns the error, and the next call
// tries again, from the first line not written. Codex does the same
// (write_pending_with_recovery).
type Recorder struct {
	path string
	now  func() time.Time
	// id is the session's, lockDir where its writer lock goes, lock the
	// lock, once taken (Lesson 39).
	id      string
	lockDir string
	lock    *WriterLock
	// written is Options.Written (Lesson 42).
	written func(path string)

	mu      sync.Mutex
	meta    *SessionMeta // the first line, until it is written
	pending []pending    // lines taken, not written yet, oldest first
	want    bool         // Persist was called: the session gets a file
	f       *os.File     // the file, open for appending; nil if not open
	next    uint64       // the ordinal of the next line written
	closed  bool
}

type pending struct {
	typ     string
	payload json.RawMessage
}

// New makes the Recorder of a session: its file goes under dir (the
// sessions folder of a kcodex home, say), in a folder for the day,
//
//	dir/2026/12/23/rollout-2026-12-23T16-00-00-<id>.jsonl
//
// in local time, as Codex names its files. Nothing is written yet: not
// even the folders.
func New(dir string, meta SessionMeta, opts Options) (*Recorder, error) {
	if dir == "" {
		return nil, errors.New("rollout: no folder for the files")
	}
	if meta.ID == "" {
		return nil, errors.New("rollout: no session id")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	t := now()
	if meta.SessionID == "" {
		meta.SessionID = meta.ID
	}
	if meta.Timestamp == "" {
		meta.Timestamp = Stamp(t)
	}
	t = t.Local()
	name := fileName(t.Format("2006-01-02T15-04-05"), meta.ID, opts.FileID)
	path := filepath.Join(dir, t.Format("2006"), t.Format("01"), t.Format("02"), name)
	r := &Recorder{path: path, now: now, meta: &meta, id: meta.ID, lockDir: opts.LockDir, written: opts.Written}
	if b := meta.HistoryBase; b != nil {
		// A fork's lines number on from what it takes of the other
		// file: its first line has the number of the first line it
		// leaves out. Codex's for_new_rollout (rollout's ordinal.rs).
		r.next = b.EndOrdinalExclusive
	}
	return r, nil
}

// Path is where the file is, or is to be.
func (r *Recorder) Path() string { return r.path }

// Append takes lines to write, in this order. Before Persist they wait in
// memory; from Persist on, they are written before Append returns, with
// the lines still waiting from a write that failed. An error says they
// are not written yet: they wait, and the next call tries again. A
// payload that cannot be encoded is an error too: then Append takes
// none of the lines.
func (r *Recorder) Append(items ...Item) error {
	lines := make([]pending, 0, len(items))
	for _, it := range items {
		p, err := encode(it.Payload)
		if err != nil {
			return fmt.Errorf("rollout: %s: %w", it.Type, err)
		}
		lines = append(lines, pending{it.Type, p})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	r.pending = append(r.pending, lines...)
	if !r.want {
		return nil
	}
	return r.write()
}

// Persist makes the file, if it is not there yet, and writes what waits:
// the first line, and the lines Append took. From then on Append writes
// as it goes. If it fails, the lines wait, and the next call tries again.
// Codex's persist does the same.
func (r *Recorder) Persist() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	r.want = true
	err := r.write()
	r.mu.Unlock()
	return r.wrote(err)
}

// Flush writes the lines that wait, if a write failed earlier, and says
// whether they are all in the file now. Before Persist it does nothing:
// there is no file to write yet.
func (r *Recorder) Flush() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrClosed
	}
	if !r.want {
		r.mu.Unlock()
		return nil
	}
	err := r.write()
	r.mu.Unlock()
	return r.wrote(err)
}

// Close writes what waits, if Persist was called, and closes the file. A
// Recorder never persisted leaves nothing: no file, no folder. After
// Close, everything else returns ErrClosed, and Close returns nil.
func (r *Recorder) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	var err error
	if r.want {
		err = r.write()
	}
	if r.f != nil {
		err = errors.Join(err, r.f.Close())
		r.f = nil
	}
	r.lock.Release() // once the file is closed: no one writes it after us
	r.pending = nil
	want := r.want
	r.mu.Unlock()
	if !want {
		return err // no file: nothing written
	}
	return r.wrote(err)
}

// wrote tells Options.Written that all the lines so far are in the file,
// if err says they are, and returns err. Lesson 42.
func (r *Recorder) wrote(err error) error {
	if err == nil && r.written != nil {
		r.written(r.path)
	}
	return err
}

// write writes what waits; if that fails, it drops the file, opens it
// again, and tries once more. The error of the second try is the one it
// returns. Codex's comes back the same way, the first one only logged.
func (r *Recorder) write() error {
	if err := r.writeOnce(); err == nil {
		return nil
	}
	r.drop()
	if err := r.writeOnce(); err != nil {
		r.drop()
		return err
	}
	return nil
}

// writeOnce opens the file if it is not open, and writes the first line,
// if it is not written, then the lines that wait, one at a time, oldest
// first. A line goes out of memory only once it is written.
func (r *Recorder) writeOnce() error {
	if err := r.open(); err != nil {
		return err
	}
	if r.meta != nil {
		p, err := encode(r.meta)
		if err != nil {
			return err
		}
		if err := r.writeLine(SessionMetaLine, p); err != nil {
			return err
		}
		r.meta = nil
	}
	for len(r.pending) > 0 {
		if err := r.writeLine(r.pending[0].typ, r.pending[0].payload); err != nil {
			return err
		}
		r.pending = r.pending[1:]
	}
	return nil
}

// writeLine writes one line, timestamp and ordinal first, with one write.
func (r *Recorder) writeLine(typ string, payload json.RawMessage) error {
	b, err := encode(Line{Timestamp: Stamp(r.now()), Ordinal: r.next, Type: typ, Payload: payload})
	if err != nil {
		return err
	}
	if _, err := r.f.Write(append(b, '\n')); err != nil {
		return err
	}
	r.next++
	return nil
}

// open opens the file for appending, and makes it, and its folders, if
// they are not there. A file is the session's own: no one else may read
// it (0600, in folders of 0700). If its last byte is not a newline, it
// ends that line first: a write that failed half-way left half a line,
// and the next line must not run on from it. Codex does the same as it
// opens a file (ensure_rollout_is_newline_terminated).
func (r *Recorder) open() error {
	if r.f != nil {
		return nil
	}
	if r.lock == nil && r.lockDir != "" { // the session's writer lock first (Lesson 39)
		l, err := Lock(r.lockDir, r.id)
		if err != nil {
			return err
		}
		r.lock = l
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	// A cold session's file may be compressed: put it back first, with
	// the lock held (Lesson 43).
	if err := decompress(r.path); err != nil {
		return err
	}
	f, err := os.OpenFile(r.path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if err := endLine(f); err != nil {
		_ = f.Close()
		return err
	}
	r.f = f
	return nil
}

// drop closes the file: the next write opens it again.
func (r *Recorder) drop() {
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
}

// endLine writes a newline at the end of f, unless f is empty or ends
// with one already.
func endLine(f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return nil
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, st.Size()-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	_, err = f.Write([]byte{'\n'})
	return err
}

// Stamp is a line's timestamp: UTC, to the millisecond, as Codex writes
// it ("[year]-[month]-[day]T[hour]:[minute]:[second].[subsecond
// digits:3]Z"). Exported for a store that keeps the lines elsewhere
// (Lesson 43), to stamp them alike.
func Stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Payload is what Append makes of an item's payload: its JSON, as it goes
// into a line. Exported for a store that keeps the lines elsewhere
// (Lesson 43), to keep the same bytes.
func Payload(v any) (json.RawMessage, error) { return encode(v) }

// encode is json.Marshal, but for <, > and &, which it leaves as they
// are: the interrupt marker is <turn_aborted>, not \u003cturn_aborted\u003e.
// Codex's serde_json writes them as they are too.
func encode(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}
