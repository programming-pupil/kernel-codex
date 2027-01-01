package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 72: the scripts of a session. One that takes long runs on, under a
// number, when the call that started it is over; wait finds it by that. The
// same as Lesson 50's commands (unifiedexec.Manager), with one difference:
// what a script does, it does by calls of the session's tools.

const (
	// maxRunning is how many scripts run at a time. Each may take 256 MB
	// (codemode.DefaultLimits), so all of them two gigabytes. Codex has one
	// process for the scripts of all its sessions, and stops at 2,048
	// (MAX_ACTIVE_CELLS).
	maxRunning = 8
	// maxKept is how many scripts that are over are kept for somebody to
	// ask how it went. One more, and the oldest is let go.
	maxKept = 8
)

// Cells are the scripts of a session: those that run, and those that are
// over and whose end nobody has been told yet. It is safe for use by many
// goroutines.
type Cells struct {
	mu     sync.Mutex
	first  int     // the first ID given here; the ones before were given before the session was resumed, or forked
	next   int     // the next one
	cells  []*cell // the oldest first
	letGo  []int   // over, and gone to make room
	closed bool

	// store is what the scripts keep for each other; before says that there
	// were scripts before this session was resumed, or forked, and what they
	// kept is not here. Lesson 73.
	store  codemode.Store
	before bool
	notice func(codexapi.Item) // OnNotice
	host   *codemode.Host      // RunIn
}

// cell is a script, and what there is to say of it once it is over.
type cell struct {
	*codemode.Cell
	id     int
	call   string // the call that started it. Lesson 110
	source string // the script, for Kept
	note   string // of tools it calls that there are none of (missing)
	told   bool   // somebody has its end
	// whole is where all goes that it shows. Lesson 92.
	whole whole
}

// NewCells returns the scripts of a session that has none yet. last is the
// highest ID the session's history has (LastCell), 0 for none: the first one
// started here gets the next. In Codex a session resumed starts again at 1,
// and an ID in its history may be another script's by then.
func NewCells(last int) *Cells { return &Cells{first: last + 1, next: last + 1} }

// Scripted is what the history of a session tells of the scripts it had. The history
// may have been made short since, and more than once: See each of them, the long ones
// too. Lesson 99.
type Scripted struct {
	last int  // the highest ID
	any  bool // whether there was one
}

// See adds what items, a history, tells.
func (b *Scripted) See(items []codexapi.Item) {
	b.last = max(b.last, LastCell(items))
	b.any = b.any || slices.ContainsFunc(items, func(it codexapi.Item) bool {
		return it.IsToolCall() && it.QualifiedName() == CodeModeName
	})
}

// Cells returns the scripts of a session that goes on from there: none yet, and
// nothing stored. Lesson 73.
func (b Scripted) Cells() *Cells {
	t := NewCells(b.last)
	t.before = b.any
	return t
}

// CellsAfter returns the scripts of a session that goes on from items, all it ever
// had.
func CellsAfter(items []codexapi.Item) *Cells {
	var b Scripted
	b.See(items)
	return b.Cells()
}

// OnNotice has f get what a script says while nobody waits for it (notify):
// an item for the history (codexapi.ScriptNotice). f is called by the
// script, which stands still meanwhile, and several may call it at once. Set
// it before any script starts; without it, what they say waits to be looked
// at. Lesson 73.
func (t *Cells) OnNotice(f func(codexapi.Item)) { t.notice = f }

// RunIn gives each script a process of its own, by h; nil: they run in this
// one. Set it before any script starts. Lesson 74.
func (t *Cells) RunIn(h *codemode.Host) { t.host = h }

// Why a script was stopped: the Err of its Outcome.
var (
	// errTerminated: the model said so.
	errTerminated = errors.New("the script was stopped")
	// errClosed: the session is over.
	errClosed = errors.New("the session is closed: no new scripts")
)

// start starts s, the script of call, under the next ID, if there is room.
func (t *Cells) start(ctx context.Context, s codemode.Script, w whole, call Call, note string) (*cell, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, errClosed
	}
	t.sweep()
	if busy := t.busy(); len(busy) >= maxRunning {
		return nil, fmt.Errorf("%d scripts are running, and no more can (cells %s): wait for one, or stop one with wait and terminate, then run this one again", len(busy), list(busy))
	}
	s.Store, s.Host = &t.store, t.host
	if t.notice != nil {
		it, id := codexapi.Item{Type: "function_call", CallID: call.ID}, t.next
		if call.Freeform {
			it.Type = "custom_tool_call"
		}
		s.Notify = func(text string) { t.notice(codexapi.ScriptNotice(it, id, text)) }
	}
	c := &cell{Cell: codemode.Start(ctx, s), id: t.next, call: call.ID, source: s.Source, note: note, whole: w}
	t.next++
	t.cells = append(t.cells, c)
	return c, nil
}

// find returns the script id. The error says why there is none: over is not
// the same as never started, and a model that hears "not found" starts it
// again.
func (t *Cells) find(id int) (*cell, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.cells {
		if c.id == id && !c.told {
			return c, nil
		}
	}
	switch {
	case id > 0 && id < t.first:
		return nil, fmt.Errorf("script %d is not to be had here: it was started before this session was resumed, or forked. What it did is done; look at what is there before you run it again", id)
	case id <= 0 || id >= t.next:
		return nil, fmt.Errorf("there is no script %d", id)
	case slices.Contains(t.letGo, id):
		return nil, fmt.Errorf("script %d is over, but how it went is not known any more: more than %d scripts ended without anybody asking", id, maxKept)
	}
	return nil, fmt.Errorf("script %d is over, and you have been told all of it", id)
}

// tell says that somebody has c's end.
func (t *Cells) tell(c *cell) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c.told = true
	t.sweep()
}

// sweep lets go of what nobody needs: scripts whose end was told, if nothing
// of them is left, and the oldest of too many that are over.
func (t *Cells) sweep() {
	t.cells = slices.DeleteFunc(t.cells, func(c *cell) bool { return c.told && closed(c.Gone()) })
	over := 0
	for i := len(t.cells) - 1; i >= 0; i-- {
		if c := t.cells[i]; !c.told && closed(c.Over()) {
			if over++; over > maxKept {
				c.told, t.letGo = true, append(t.letGo, c.id)
				c.whole.log.Drop()
			}
		}
	}
}

// busy are the IDs of the scripts that take up memory, and a processor. One
// that was told to stop and cannot (codemode.Run) does, until it is gone. In a
// process of its own, that is at once.
func (t *Cells) busy() []int {
	var ids []int
	for _, c := range t.cells {
		if !closed(c.Gone()) || !closed(c.Over()) {
			ids = append(ids, c.id)
		}
	}
	return ids
}

// Running are the IDs of the scripts that are not over, the oldest first.
func (t *Cells) Running() []int {
	t.mu.Lock()
	defer t.mu.Unlock()
	var ids []int
	for _, c := range t.cells {
		if !closed(c.Over()) {
			ids = append(ids, c.id)
		}
	}
	return ids
}

// Script is one of the scripts the model can go on with, by its ID (wait).
type Script struct {
	ID     int
	Source string // without the line that says how long to wait (codemode.ReadPragma)
	Over   bool   // it is over, and nobody has been told how it went
}

// Kept are those, the oldest first, and what they and the ones before have stored,
// the longest value first. Lesson 99.
func (t *Cells) Kept() (scripts []Script, stored []codemode.Stored) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.cells {
		if !c.told {
			source := c.source
			if first, rest, ok := strings.Cut(source, "\n"); ok && strings.HasPrefix(strings.TrimSpace(first), codemode.Pragma) {
				source = rest
			}
			scripts = append(scripts, Script{ID: c.id, Source: source, Over: closed(c.Over())})
		}
	}
	return scripts, t.store.List()
}

// Stop ends the scripts that run, and the calls they have made, and waits
// until they are over, or ctx is. It returns their IDs. How far each got is
// there for whoever asks (wait). The reason is ctx's error, canceled, as of
// a turn the user stopped.
func (t *Cells) Stop(ctx context.Context) []int {
	t.mu.Lock()
	running := slices.DeleteFunc(slices.Clone(t.cells), func(c *cell) bool { return closed(c.Over()) })
	t.mu.Unlock()
	var ids []int
	for _, c := range running {
		c.Stop(context.Canceled)
		ids = append(ids, c.id)
	}
	for _, c := range running {
		select {
		case <-c.Over():
		case <-ctx.Done():
		}
	}
	return ids
}

// Untold are those of ids that are over and whose end the model has not
// been told: it can ask.
func (t *Cells) Untold(ids []int) []int {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []int
	for _, c := range t.cells {
		if !c.told && slices.Contains(ids, c.id) {
			out = append(out, c.id)
		}
	}
	return out
}

// Close ends the scripts, as Stop does, and lets none start any more. When
// it returns, all are over: a script nothing can stop is left to itself a
// second after it was told to (codemode.Run), if it runs in this process.
func (t *Cells) Close() {
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	t.Stop(context.Background())
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.cells {
		c.whole.log.Drop() // Lesson 92: nobody asks any more
	}
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func list(ids []int) string {
	return strings.Trim(strings.ReplaceAll(fmt.Sprint(ids), " ", ", "), "[]")
}

// How long a call waits for a script. The same as for a command (Lesson 50),
// but for the longest: a script that draws three pictures is worth two
// minutes in one go.
const (
	defaultYield = 10 * time.Second
	minYield     = 250 * time.Millisecond
	maxYield     = 5 * time.Minute
	// minPoll is what wait waits at least: a model that asks every 250 ms
	// pays a request each time.
	minPoll = 5 * time.Second
	// yieldGrace is added to a wait of ten seconds or more, as in Codex
	// (YIELD_GRACE_PERIOD). What a script calls is often over just after
	// that: a command it runs hands back at ten seconds itself. One second
	// more spares a request.
	yieldGrace = time.Second
)

// waitFor is how long to wait if asked for ms milliseconds, nil: not asked.
func waitFor(ms *uint64, least time.Duration) time.Duration {
	d := min(max(yieldOf(ms, defaultYield), least), maxYield)
	if d >= defaultYield {
		d += yieldGrace
	}
	return d
}
