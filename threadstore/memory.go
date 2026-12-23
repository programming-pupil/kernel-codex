package threadstore

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Memory keeps sessions in the memory of this process: gone with it. For
// a program that keeps nothing on disk, and for tests, which get a store
// as fast as memory and leave nothing behind. Codex's InMemoryThreadStore
// is the same, "for tests and debug configs", selected by its config
// (experimental_thread_store = { in_memory = { id = ... } }).
//
// It keeps what a Local keeps, by the same rules (storetest checks both):
// the lines of each session, numbered from 0, its session_meta first;
// nothing before Persist; one writer at a time. Only where: a slice of
// lines in a map, not a file. Its Threads have no Path.
type Memory struct {
	now func() time.Time

	mu       sync.Mutex
	sessions map[string]*memSession
}

// memSession is a session Memory keeps: its lines, and whether a Thread
// is writing it.
type memSession struct {
	lines   []rollout.Line
	writing bool
	name    string // SetName's: Lesson 44
	// archived: Archive's. touched: when Unarchive brought it back, a
	// time it was written to.
	archived bool
	touched  time.Time
}

// NewMemory is an empty store in memory. now tells the time of each line:
// nil, time.Now.
func NewMemory(now func() time.Time) *Memory {
	if now == nil {
		now = time.Now
	}
	return &Memory{now: now, sessions: make(map[string]*memSession)}
}

// Create is the writer of a new session: its lines wait in it until
// Persist, which keeps it, and takes its writer.
func (m *Memory) Create(meta rollout.SessionMeta) (Thread, error) {
	if meta.ID == "" {
		return nil, fmt.Errorf("threadstore: no session id")
	}
	if meta.SessionID == "" {
		meta.SessionID = meta.ID
	}
	if meta.Timestamp == "" {
		meta.Timestamp = rollout.Stamp(m.now())
	}
	first, err := rollout.Payload(meta)
	if err != nil {
		return nil, err
	}
	return &memThread{m: m, id: meta.ID, pending: []line{{rollout.SessionMetaLine, first}}}, nil
}

// Resume takes the writer of session id, and reads it back.
func (m *Memory) Resume(id string) (*rollout.Saved, Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.archived {
		return nil, nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if s.writing {
		return nil, nil, fmt.Errorf("thread %s %w", id, rollout.ErrLocked)
	}
	s.writing = true
	return saved(id, s.lines), &memThread{m: m, id: id, kept: true, owner: true}, nil
}

// Load reads session id back: a copy of its lines.
func (m *Memory) Load(id string) (*rollout.Saved, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.archived {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return saved(id, s.lines), nil
}

// List lists the sessions it keeps, as Local does its files.
func (m *Memory) List(p ListParams) (*ThreadPage, error) {
	all, _ := m.infos()
	return PageThreads(all, p)
}

// Search searches the lines of the sessions it keeps, as Local does its
// files: in the order of the list, until the page is full.
func (m *Memory) Search(p SearchParams) (*SearchPage, error) {
	mt, err := newMatcher(p.Term)
	if err != nil {
		return nil, err
	}
	all, lines := m.infos()
	keep, err := sorted(all, ListParams{Sort: p.Sort, Cursor: p.Cursor, Archived: p.Archived})
	if err != nil {
		return nil, err
	}
	return searchSorted(keep, p, func(i ThreadInfo) (string, bool, error) {
		snip, ok := mt.inLines(lines[i.ID])
		return snip, ok, nil
	})
}

// infos are the ThreadInfos of the sessions it keeps, and their lines.
func (m *Memory) infos() ([]ThreadInfo, map[string][]rollout.Line) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := make([]ThreadInfo, 0, len(m.sessions))
	lines := make(map[string][]rollout.Line, len(m.sessions))
	for id, s := range m.sessions {
		i := infoOf(id, s.lines)
		i.Name, i.Archived = s.name, s.archived
		if s.touched.After(i.UpdatedAt) {
			i.UpdatedAt = s.touched
		}
		all = append(all, i)
		lines[id] = s.lines // only appended to: those below its length stay as they are
	}
	return all, lines
}

// SetName names session id name.
func (m *Memory) SetName(id, name string) error {
	name = rollout.NormalizeName(name)
	if name == "" {
		return errNoName
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.archived {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	s.name = name
	return nil
}

// Archive marks session id archived. Codex's InMemoryThreadStore only
// counts the calls; this one keeps the mark, by the rules a Local keeps:
// storetest checks both.
func (m *Memory) Archive(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.archived {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if s.writing {
		return fmt.Errorf("thread %s %w", id, rollout.ErrLocked)
	}
	s.archived = true
	return nil
}

// Unarchive takes the mark off, and touches the session: now is when it
// was last written to.
func (m *Memory) Unarchive(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || !s.archived {
		return fmt.Errorf("%w: no archived session %s", ErrNotFound, id)
	}
	s.archived, s.touched = false, m.now()
	return nil
}

// saved is lines, read back: copied, so that what the caller does with
// them does not change what is kept.
func saved(id string, lines []rollout.Line) *rollout.Saved {
	s := &rollout.Saved{Lines: slices.Clone(lines)}
	s.Meta.ID = id
	if len(lines) > 0 {
		// The first line is the session_meta Create encoded: it decodes.
		_ = json.Unmarshal(lines[0].Payload, &s.Meta)
	}
	return s
}

// line is a line not kept yet: its type, and its payload, encoded.
type line struct {
	typ     string
	payload []byte
}

// memThread is the writer of a session Memory keeps.
type memThread struct {
	m  *Memory
	id string

	mu      sync.Mutex
	pending []line // taken, not kept yet: before Persist
	kept    bool   // Persist was called: each Append is kept as it comes
	owner   bool   // the session is in the store, and this is its writer
	closed  bool
}

func (t *memThread) Append(items ...rollout.Item) error {
	lines := make([]line, 0, len(items))
	for _, it := range items {
		p, err := rollout.Payload(it.Payload)
		if err != nil {
			return fmt.Errorf("threadstore: %s: %w", it.Type, err)
		}
		lines = append(lines, line{it.Type, p})
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return rollout.ErrClosed
	}
	t.pending = append(t.pending, lines...)
	if !t.kept {
		return nil
	}
	return t.keep()
}

func (t *memThread) Persist() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return rollout.ErrClosed
	}
	t.kept = true
	return t.keep()
}

// Flush has nothing to do: Memory keeps each line as it takes it.
func (t *memThread) Flush() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return rollout.ErrClosed
	}
	return nil
}

func (t *memThread) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	t.pending = nil
	if !t.owner {
		return nil // never kept: nothing to let go of
	}
	t.m.mu.Lock()
	t.m.sessions[t.id].writing = false
	t.m.mu.Unlock()
	return nil
}

// Path is "": Memory keeps no file.
func (t *memThread) Path() string { return "" }

// keep moves what waits into the store: the session made, and its writer
// taken, the first time. t.mu is held.
func (t *memThread) keep() error {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	s := t.m.sessions[t.id]
	switch {
	case s == nil:
		s = &memSession{writing: true}
		t.m.sessions[t.id] = s
		t.owner = true
	case !t.owner: // a session of this id is kept already: not ours
		return fmt.Errorf("thread %s %w", t.id, rollout.ErrLocked)
	}
	now := rollout.Stamp(t.m.now())
	for _, l := range t.pending {
		s.lines = append(s.lines, rollout.Line{Timestamp: now, Ordinal: uint64(len(s.lines)), Type: l.typ, Payload: l.payload})
	}
	t.pending = nil
	return nil
}

// Delete forgets session id.
func (m *Memory) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if s.writing {
		return fmt.Errorf("thread %s %w", id, rollout.ErrLocked)
	}
	delete(m.sessions, id)
	return nil
}
