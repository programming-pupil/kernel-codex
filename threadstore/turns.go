package threadstore

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 43: a long session, read a page at a time. A client that shows a
// session shows its last turns first, and older ones as the reader
// scrolls up to them: Codex's app-server lists a thread's turns so
// (thread/turns/list), 25 to a page by default, newest first. Reading the
// whole session for each page costs the whole session each time, and a
// session of a few thousand turns is tens of megabytes. So a store that
// can reads only the page: Local, from the end of the file backwards
// (Turns). One that cannot is read whole, and paged in memory: what
// Codex's app-server does for a thread its store cannot page, as its
// comment says, "it still replays the entire rollout on every request".

// Turn is a turn of a session, as kept: the lines from its task_started
// on, up to the next turn's.
type Turn struct {
	// ID is the turn's id, as its task_started says.
	ID string
	// Status is how it went, as its lines say: "completed" (a
	// task_complete), "failed" (one with an error), "interrupted" (a
	// turn_aborted), or "in_progress": none of them, yet. Codex's
	// StoredTurnStatus has the same four.
	Status string
	// Lines are its lines, in order: its task_started first.
	Lines []rollout.Line
}

// TurnsParams say which page of turns to read.
type TurnsParams struct {
	// Cursor is the Next of the page before, "" for the first page.
	Cursor string
	// Limit is how many turns a page has, at most: 0, DefaultTurnsLimit;
	// above MaxTurnsLimit, MaxTurnsLimit. Codex's app-server's are 25 and
	// 100, the same.
	Limit int
	// Asc pages from the first turn on. Not set: from the last turn
	// back, newest first, as Codex's default sort_direction, Desc.
	Asc bool
}

// The size of a page: Codex's THREAD_TURNS_DEFAULT_LIMIT and
// THREAD_TURNS_MAX_LIMIT.
const (
	DefaultTurnsLimit = 25
	MaxTurnsLimit     = 100
)

// TurnPage is a page of turns.
type TurnPage struct {
	// Turns are the page's, in the order it reads them: newest first,
	// unless Asc.
	Turns []Turn
	// Next is the cursor of the page after, "" if there is none.
	Next string
	// Skipped counts the lines read for the page that could not be: not
	// JSON, not a line. They are left out, as rollout.Load leaves them.
	Skipped int
}

// TurnLister is a Store that reads a session's turns a page at a time,
// reading little more than the page.
type TurnLister interface {
	Turns(id string, p TurnsParams) (*TurnPage, error)
}

// ErrInvalidCursor: the cursor is not one the store gave out for this
// session and this direction, or the session has changed under it.
// Codex's words, "invalid cursor".
var ErrInvalidCursor = errors.New("threadstore: invalid cursor")

// Turns is a page of session id's turns in s: s's own, if it is a
// TurnLister; else all of the session, read back (Load), then paged.
func Turns(s Store, id string, p TurnsParams) (*TurnPage, error) {
	if l, ok := s.(TurnLister); ok {
		return l.Turns(id, p)
	}
	saved, err := s.Load(id)
	if err != nil {
		return nil, err
	}
	return PageTurns(id, saved.Lines, p)
}

// limit is p's Limit, put in range.
func (p TurnsParams) limit() int {
	switch {
	case p.Limit <= 0:
		return DefaultTurnsLimit
	case p.Limit > MaxTurnsLimit:
		return MaxTurnsLimit
	}
	return p.Limit
}

// cursor is where a page starts: the task_started line of a turn, by its
// ordinal and, in a file, its offset. Asc, the page starts at that turn;
// newest first, it starts at the turn before it. It names its session
// and its direction: a cursor of another session, or the other way, is
// no use. Codex's HistoryCursor has the thread and the ordinal too, and
// what it pages (turns or items), not the direction: the request gives
// it, and each page gives a cursor back the other way as well
// (thread_history/read.rs, segment_paging.rs). It pages by the ordinal
// alone, in its database.
type cursor struct {
	Thread  string `json:"thread"`
	Ordinal uint64 `json:"ordinal"`
	Offset  int64  `json:"offset"`
	Asc     bool   `json:"asc,omitempty"`
}

// String is the cursor as a client holds it: opaque, URL-safe.
func (c cursor) String() string {
	b, _ := json.Marshal(c) // a struct of strings and numbers: it encodes
	return base64.RawURLEncoding.EncodeToString(b)
}

// parseCursor reads p's cursor: nil for the first page.
func parseCursor(id string, p TurnsParams) (*cursor, error) {
	if p.Cursor == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(p.Cursor)
	var c cursor
	if err != nil || json.Unmarshal(b, &c) != nil || c.Thread != id || c.Asc != p.Asc {
		return nil, fmt.Errorf("%w: %q", ErrInvalidCursor, p.Cursor)
	}
	return &c, nil
}

// event is what a line says, if it is an event: its type and its turn.
type event struct {
	Type   string `json:"type"`
	TurnID string `json:"turn_id"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// startOf is the id of the turn l starts, if it is a task_started.
func startOf(l rollout.Line) (string, bool) {
	if l.Type != rollout.EventMsgLine {
		return "", false
	}
	var ev event
	if json.Unmarshal(l.Payload, &ev) != nil || ev.Type != "task_started" {
		return "", false
	}
	return ev.TurnID, true
}

// turn is the turn of lines, the first its task_started, with its status.
func turn(id string, lines []rollout.Line) Turn {
	t := Turn{ID: id, Status: "in_progress", Lines: lines}
	for _, l := range lines[1:] {
		if l.Type != rollout.EventMsgLine {
			continue
		}
		var ev event
		if json.Unmarshal(l.Payload, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "task_complete":
			t.Status = "completed"
			if ev.Error != nil {
				t.Status = "failed"
			}
		case "turn_aborted":
			t.Status = "interrupted"
		}
	}
	return t
}

// PageTurns is a page of the turns of session id, from all its lines:
// what Turns does for a store that is no TurnLister. The lines before
// the first turn (the session_meta, ...) are no turn's.
func PageTurns(id string, lines []rollout.Line, p TurnsParams) (*TurnPage, error) {
	c, err := parseCursor(id, p)
	if err != nil {
		return nil, err
	}
	var turns []Turn
	var starts []uint64 // the ordinal of each turn's task_started
	for i, l := range lines {
		tid, ok := startOf(l)
		if !ok {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if _, ok := startOf(lines[j]); ok {
				end = j
				break
			}
		}
		turns = append(turns, turn(tid, slices.Clone(lines[i:end])))
		starts = append(starts, l.Ordinal)
	}
	// The turns of the page: from the cursor's on, or before it.
	from, to := 0, len(turns)
	if c != nil {
		at := slices.Index(starts, c.Ordinal)
		if at < 0 {
			return nil, fmt.Errorf("%w: no turn starts at line %d", ErrInvalidCursor, c.Ordinal)
		}
		if p.Asc {
			from = at
		} else {
			to = at
		}
	}
	n := p.limit()
	page := &TurnPage{}
	if p.Asc {
		end := min(from+n, to)
		page.Turns = turns[from:end]
		if end < to {
			page.Next = cursor{Thread: id, Ordinal: starts[end], Asc: true}.String()
		}
	} else {
		start := max(to-n, from)
		page.Turns = turns[start:to]
		slices.Reverse(page.Turns)
		if start > from {
			page.Next = cursor{Thread: id, Ordinal: starts[start]}.String()
		}
	}
	return page, nil
}
