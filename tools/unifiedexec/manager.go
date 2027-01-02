package unifiedexec

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// How long a call waits for a command. All Codex's
// (core/src/unified_exec/mod.rs), and so is how they are clamped.
const (
	// DefaultExecYield is how long exec_command waits when the model does
	// not say (yield_time_ms).
	DefaultExecYield = 10 * time.Second
	// DefaultWriteYield is write_stdin's: short, for a write that wants
	// the command's answer; a poll waits minEmptyYield at least anyway.
	DefaultWriteYield = 250 * time.Millisecond

	minYield = 250 * time.Millisecond // a shorter wait would see little
	maxYield = 30 * time.Second       // what exec_command and a write wait at most
	// A poll, write_stdin with nothing to write, waits 5 s at least, so
	// that a model polling in a loop does not send a request every 250
	// ms; and up to 5 minutes, for a command that is known to take long.
	// Codex lets the user raise the 5 minutes
	// (background_terminal_max_timeout); kcodex does not.
	minEmptyYield = 5 * time.Second
	maxEmptyYield = 5 * time.Minute

	// postExitWait is how long a call waits, once the command exited, for
	// its output to close. Something it started may hold the pipe open
	// for an hour; the answer does not wait for that. Codex:
	// POST_EXIT_CLOSE_WAIT_CAP.
	postExitWait = 50 * time.Millisecond
)

// The table of sessions.
const (
	// maxSessions is how many sessions a Manager keeps. Starting one more
	// stops one that has not been used for the longest time. Codex:
	// MAX_UNIFIED_EXEC_PROCESSES.
	maxSessions = 64
	// protectedSessions is how many of the sessions used last are never
	// stopped to make room: the ones the model is likely working with.
	protectedSessions = 8
	// firstSessionID is the first session's ID; each one after gets the
	// next number. Codex starts at 1000 too, in its tests; otherwise it
	// picks at random between 1000 and 99999, and reuses the IDs of
	// sessions gone (allocate_process_id). Why at random it does not say.
	// kcodex never reuses one: a model that polls a session long gone
	// should hear that it is gone, not get some other command's output.
	firstSessionID = 1000
)

// ErrStdinClosed is what writing anything but an interrupt to a session
// without a terminal gets: its stdin is /dev/null. It tells the model how
// to get one that takes input. Codex's words (UnifiedExecError's
// StdinClosed).
var ErrStdinClosed = errors.New("stdin is closed for this session; rerun exec_command with tty=true to keep stdin open")

// errClosed is what Exec gets once the Manager is closed.
var errClosed = errors.New("the session is closed: no new commands")

// UnknownSessionError is what a call on a session the Manager does not
// have gets: never started, exited and collected, or stopped. Codex's
// words (UnknownProcessId).
type UnknownSessionError struct{ ID int }

func (e UnknownSessionError) Error() string { return fmt.Sprintf("Unknown process id %d", e.ID) }

// interrupt is Ctrl-C, the one thing that can be written to a session
// without a terminal: it sends SIGINT to the command and all it started.
// On a terminal it is a byte like any other, and the terminal sends the
// signal. Codex: INTERRUPT.
const interrupt = "\u0003"

// Manager runs the commands of one kcodex session, each in a session of
// its own, numbered; the model polls them by number. The sessions are
// the kcodex session's, not one turn's: a command started in one turn
// can be polled in the next. Codex keeps one per session too
// (UnifiedExecProcessManager, in SessionServices). A Manager is safe for
// use by many goroutines.
type Manager struct {
	mu       sync.Mutex
	sessions map[int]*session
	next     int // the next session's ID
	closed   bool

	// start and startTTY, if set, start a command in place of
	// Command.start and startTTY: tests' fakes.
	start, startTTY func(line, dir string) (*command, error)
}

// session is one command the Manager keeps, and can be polled.
type session struct {
	id       int
	line     string // the command line
	dir      string // where it was started
	cmd      *command
	lastUsed time.Time
	// busy is held by the call waiting on the session. Calls on one
	// session take turns, and a session someone waits on is never
	// stopped to make room. Codex: interaction_lock.
	busy chan struct{}
	// handed is whether an answer has given its ID: the call that started it
	// is over. Until then it is that call's. Lesson 83.
	handed bool
	// fromSaved is the Command's.
	fromSaved bool
}

// NewManager returns a Manager with no sessions.
func NewManager() *Manager {
	return &Manager{sessions: map[int]*session{}, next: firstSessionID}
}

// Exec runs line, a shell command line, in dir. It waits up to yield for
// the command, clamped to 250 ms–30 s, and returns what the command wrote
// meanwhile. A command that exited by then is done: the Output says how
// it exited. One still running keeps running, in a session of its own,
// and the Output says its ID: write_stdin polls it.
//
// The command does not have to finish within yield, nor does it get
// killed when yield is up. A command that writes nothing for a minute and
// then exits waits for no one; the turn goes on meanwhile.
//
// If ctx ends first, Exec returns ctx's error and an Output with how long
// it waited and, if the command still runs, its ID. The command goes on:
// what it wrote stays for the next poll.
func (m *Manager) Exec(ctx context.Context, line, dir string, yield time.Duration) (Output, error) {
	return m.Run(ctx, Command{Line: line, Dir: dir}, yield)
}

// ExecTTY runs line as Exec does, on a terminal of its own, 24 rows by 80
// columns: programs that behave otherwise without one, or do not start,
// behave as for a person, and Write types at them. The end of the lines
// it writes is "\r\n", as a terminal has it. Codex's exec_command with
// tty=true. Lesson 51.
func (m *Manager) ExecTTY(ctx context.Context, line, dir string, yield time.Duration) (Output, error) {
	return m.Run(ctx, Command{Line: line, Dir: dir, TTY: true}, yield)
}

// Run runs c as Exec does, or ExecTTY if c.TTY, with the environment c
// says. Lesson 53.
func (m *Manager) Run(ctx context.Context, c Command, yield time.Duration) (Output, error) {
	yield = min(max(yield, minYield), maxYield)
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return Output{}, errClosed
	}
	cmd, err := m.startCommand(c)
	if err != nil {
		c.Log.Drop()
		return Output{}, err
	}
	answered := false // else nobody will ever ask what it wrote (letGo)
	begin := time.Now()
	var s *session
	if !cmd.hasExited() {
		// In the table before the wait, as in Codex: if the turn is
		// stopped while it waits, the command is still there, to poll or
		// to stop with the rest.
		if s, err = m.add(c, cmd, begin); err != nil {
			cmd.log.Drop()
			return Output{}, err
		}
		defer func() {
			m.hand(s)
			m.letGo(s, answered)
		}()
	}
	if err = wait(ctx, cmd, begin.Add(yield)); err == nil {
		err = drawing(ctx, cmd)
	}
	out := Output{Wall: time.Since(begin), fromSaved: c.FromSaved}
	if err != nil {
		if s == nil {
			cmd.log.Drop()
		}
		if s != nil && !cmd.hasExited() {
			out.SessionID = s.id
		}
		return out, err
	}
	answered = true
	return m.finish(out, s, cmd, nil), nil
}

// startCommand starts c.
func (m *Manager) startCommand(c Command) (*command, error) {
	switch {
	case c.TTY && m.startTTY != nil:
		return m.startTTY(c.Line, c.Dir)
	case c.TTY:
		return c.startTTY()
	case m.start != nil:
		return m.start(c.Line, c.Dir)
	}
	return c.start()
}

// letGo ends a call's hold on s. If the call has no answer, and the session has
// left the table meanwhile, there is no other to come: what was saved of it, and
// nobody was told of, goes; if it has one, Output.Done sees to that. Whoever
// takes a session out of the table looks whether a call holds it after that,
// this looks at the table after it let go: one of the two sees the other.
// Lesson 92.
func (m *Manager) letGo(s *session, answered bool) {
	<-s.busy
	if !answered && m.lookup(s.id) != s {
		s.cmd.log.Drop()
	}
}

// Write writes chars to session id, waits for it, and returns what it
// wrote meanwhile, as Exec does. chars "" only polls. On a terminal
// (ExecTTY), the rest is typed at it, byte for byte: "y\n", an arrow
// key's "\u001b[A", a Ctrl-C, "\u0003". A command without one has its
// stdin closed: "\u0003" interrupts it, anything else gets
// ErrStdinClosed. A poll waits yield clamped to 5 s–5 min; a write waits
// it clamped to 250 ms–30 s.
//
// The first thing to come after a write is, on a terminal, the echo of
// what was typed: one more reason not to answer as soon as something
// comes in. Codex waits 100 ms after it wrote, and then as long as yield
// says ("so that we are more likely to capture its output in the poll
// below"); 250 ms at least are enough for that here.
func (m *Manager) Write(ctx context.Context, id int, chars string, yield time.Duration) (Output, error) {
	s := m.lookup(id)
	if s == nil {
		return Output{}, UnknownSessionError{id}
	}
	select {
	case s.busy <- struct{}{}:
	case <-ctx.Done():
		return Output{}, ctx.Err()
	}
	answered := false
	defer func() { m.letGo(s, answered) }()
	if !m.touch(s) { // stopped, or collected, while this call waited its turn
		return Output{}, UnknownSessionError{id}
	}
	c := s.cmd
	yield = max(yield, minYield)
	if chars == "" {
		yield = min(max(yield, minEmptyYield), maxEmptyYield)
	} else {
		yield = min(yield, maxYield)
	}
	begin := time.Now()
	deadline := begin.Add(yield)
	before := c.look()
	var typed error
	switch {
	case chars == "":
	case c.typeIn != nil:
		typed = c.typeIn(ctx, c.keys(chars), deadline)
	case chars == interrupt:
		if err := c.interrupt(); err != nil {
			return Output{}, err
		}
	default:
		return Output{}, ErrStdinClosed
	}
	err := wait(ctx, c, deadline)
	if err == nil {
		err = drawing(ctx, c)
	}
	out := Output{Wall: time.Since(begin)}
	// Typing at a command that just exited fails: then its last output is
	// the answer, not that. Codex does the same.
	if typed != nil && !c.hasExited() {
		return out, typed
	}
	if err != nil {
		if !c.hasExited() {
			out.SessionID = id
		}
		return out, err
	}
	answered = true
	return m.finish(out, s, c, before), nil
}

// wait waits for c until deadline, or until c exited and its output
// closed, or postExitWait after c exited, whichever comes first. Output
// coming in does not end the wait: the call answers once, with all of
// it. If ctx ends first, wait returns its error. Codex:
// collect_output_until_deadline.
//
// wait reads nothing: the output stays in c until the call is done
// waiting. Codex reads it as it comes, into the call's own buffer; when
// the turn is stopped, the call is dropped, and what it read with it,
// though the next poll would want it.
func wait(ctx context.Context, c *command, deadline time.Time) error {
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	case <-c.exited:
	}
	t.Reset(min(postExitWait, time.Until(deadline)))
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
	case <-t.C:
	}
	return nil
}

// finish fills out with what c wrote since it was last read and how it
// is doing; before is what it had on the screen before the call. A command
// that exited is done with: its session, s, if it has one, leaves the table,
// and what it started is stopped, as Codex stops it when it drops the
// process.
func (m *Manager) finish(out Output, s *session, c *command, before *drawn) Output {
	p := c.take()
	p.since(before)
	if out.screen = p.screen; out.screen != nil {
		out.screen.over = p.over
	}
	out.text, out.omitted, out.color, out.raw = p.text(), p.omitted, p.color, p.raw
	out.log, out.lines = c.log, p.lines
	out.lines.Washed = p.changed()
	if c.cage != nil && c.cage.Said != nil {
		out.held = c.cage.Said(out.text, p.over && c.exitCode() != 0)
	}
	out.fromSaved = out.fromSaved || s != nil && s.fromSaved
	out.OriginalTokens = p.tokens("")
	out.ChunkID = chunkID()
	if !p.over {
		out.SessionID = s.id
		out.gone = func() bool { return m.lookup(s.id) != s }
		return out
	}
	c.log.Close()
	out.ExitCode = c.exitCode()
	if s != nil {
		m.remove(s)
	}
	c.stop(false)
	return out
}

// chunkID is six random hex digits, new for each answer. Codex:
// generate_chunk_id.
func chunkID() string { return fmt.Sprintf("%06x", rand.IntN(1<<24)) }

// add puts c in the table, in a new session, held busy by the caller,
// who lets go of s.busy when done. If the table is full, it stops a
// session to make room (evict).
func (m *Manager) add(run Command, c *command, now time.Time) (*session, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		c.stop(false)
		return nil, errClosed
	}
	var evicted *session
	if len(m.sessions) >= maxSessions {
		if evicted = m.evict(); evicted != nil {
			delete(m.sessions, evicted.id)
		}
	}
	s := &session{id: m.next, line: run.Line, dir: run.Dir, fromSaved: run.FromSaved, cmd: c, lastUsed: now, busy: make(chan struct{}, 1)}
	s.busy <- struct{}{}
	m.next++
	m.sessions[s.id] = s
	m.mu.Unlock()
	if evicted != nil {
		evicted.cmd.stop(false)
		evicted.cmd.log.Drop()
	}
	return s, nil
}

// evict picks the session to stop to make room: of those not among the
// protectedSessions used last, the one used longest ago that has exited,
// or else the one used longest ago; never one a call is waiting on. It
// returns nil if there is none: the table then grows past maxSessions
// for a while. Codex: prune_processes_if_needed. m.mu is held.
func (m *Manager) evict() *session {
	ss := slices.Collect(maps.Values(m.sessions))
	slices.SortFunc(ss, func(a, b *session) int { // used last first
		return cmp.Or(b.lastUsed.Compare(a.lastUsed), cmp.Compare(b.id, a.id))
	})
	if len(ss) <= protectedSessions {
		return nil
	}
	old := ss[protectedSessions:]
	slices.Reverse(old) // used longest ago first
	free := func(s *session) bool { return len(s.busy) == 0 }
	for _, s := range old {
		if s.cmd.hasExited() && free(s) {
			return s
		}
	}
	for _, s := range old {
		if free(s) {
			return s
		}
	}
	return nil
}

func (m *Manager) lookup(id int) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// touch says whether s is still in the table, and marks it used now.
func (m *Manager) touch(s *session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[s.id] != s {
		return false
	}
	s.lastUsed = time.Now()
	return true
}

// hand notes that the call that started s is over.
func (m *Manager) hand(s *session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.handed = true
}

func (m *Manager) remove(s *session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[s.id] == s {
		delete(m.sessions, s.id)
	}
}

// Info is what List says of a session.
type Info struct {
	ID      int
	Command string // the command line
	Running bool   // false once it exited, until a poll collects it
}

// List returns the sessions in the table, by ID. A command that exited
// stays until a call collects its last output and exit code. Codex's TUI
// lists them with /ps.
func (m *Manager) List() []Info { return m.list(func(*session) bool { return true }) }

// Handed is List without the commands whose first call still waits: a script
// may wait for one while the model does something else (Lesson 72). Nobody has
// been told its ID, and who polled it would take from that call what it is
// waiting for. Codex leaves them out of what the model is told too
// (initial_exec_command_active). Lesson 83.
func (m *Manager) Handed() []Info { return m.list(func(s *session) bool { return s.handed }) }

func (m *Manager) list(which func(*session) bool) []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Info
	for _, s := range m.sessions {
		if which(s) {
			out = append(out, Info{ID: s.id, Command: s.line, Running: !s.cmd.hasExited()})
		}
	}
	slices.SortFunc(out, func(a, b Info) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// Dir is the directory the command id was started in, "" if there is none of that
// ID. Lesson 99.
func (m *Manager) Dir(id int) string {
	if s := m.lookup(id); s != nil {
		return s.dir
	}
	return ""
}

// Typed is the command id if it can be typed at: it runs, on a terminal. Else
// it is "". Lesson 110.
func (m *Manager) Typed(id int) string {
	if s := m.lookup(id); s != nil && s.cmd.typeIn != nil && !s.cmd.hasExited() {
		return s.line
	}
	return ""
}

// TerminateAll stops every command in the table, and all they started,
// and returns once they exited. A call waiting on one gets its exit
// code. Commands started later run as before. Codex:
// terminate_all_processes, for Op::CleanBackgroundTerminals (the TUI's
// /stop).
func (m *Manager) TerminateAll() {
	m.mu.Lock()
	ss := slices.Collect(maps.Values(m.sessions))
	clear(m.sessions)
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range ss {
		wg.Go(func() {
			s.cmd.stop(true)
			if len(s.busy) == 0 { // else the call that holds it has the rest (letGo)
				s.cmd.log.Drop()
			}
		})
	}
	wg.Wait()
}

// Close stops every command, as TerminateAll does, and refuses new ones:
// Exec then fails. A kcodex session closes its Manager when it shuts
// down, as Codex terminates all when its session closes.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.TerminateAll()
}
