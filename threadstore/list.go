package threadstore

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
)

// Lesson 44: the sessions a store keeps, listed a page at a time, newest
// first: Codex's list_threads, which each of its stores has.

// SortKey is what a list is sorted by.
type SortKey string

const (
	// CreatedAt: when each session started. Codex's thread/list sorts by
	// it unless asked otherwise.
	CreatedAt SortKey = "created_at"
	// UpdatedAt: when each was last written to. Codex's picker of the
	// sessions to resume sorts by it.
	UpdatedAt SortKey = "updated_at"
)

// DefaultPageSize and MaxPageSize are how many sessions a page has: Codex's
// thread/list's (THREAD_LIST_DEFAULT_LIMIT, THREAD_LIST_MAX_LIMIT).
const (
	DefaultPageSize = 25
	MaxPageSize     = 100
)

// ListParams say which sessions to list, and how.
type ListParams struct {
	// PageSize is how many a page has: 0 is DefaultPageSize; more than
	// MaxPageSize is MaxPageSize.
	PageSize int
	// Cursor, if not "", is the Next of the page before: the list goes
	// on after its last session.
	Cursor string
	// Sort is what the sessions are sorted by, newest first: "" is
	// CreatedAt.
	Sort SortKey
	// Cwd and Provider, if not "", keep only the sessions that last ran
	// there, that ask that provider.
	Cwd, Provider string
	// Title, if not "", keeps only the sessions whose title has it in
	// it, as it is, the case too: Codex's search_term of thread/list,
	// which looks at the title only (SQLite's instr, which counts the
	// case). What was said in a session is searched by Search.
	Title string
	// Name, if not "", keeps only the sessions named that, exactly: a
	// session found by its name (SetName).
	Name string
	// HandedOffFrom, if not "", keeps only the sessions opened from that one, for a job
	// (rollout.SessionMeta.HandedOff). Lesson 109.
	HandedOffFrom string
	// Archived lists the archived sessions, and only them (Archive).
	// Codex's archived of thread/list the same.
	Archived bool
}

// ThreadInfo is a session, as a list shows it.
type ThreadInfo struct {
	ID string
	// Name is what it was named (SetName): "" if it was not.
	Name string
	// Path is its file: "" in a store that keeps no file.
	Path string
	// Preview is its first message from the user.
	Preview string
	// Cwd is where it last ran; Provider and Source say what it asks,
	// and how it was started; Model is the model it last ran with.
	Cwd, Provider, Source, Model string
	// CreatedAt is when it started; UpdatedAt when it was last written
	// to: its file's time, in a store of files.
	CreatedAt, UpdatedAt time.Time
	// Archived: it was archived (Archive).
	Archived bool
	// HandedOffFrom is the session it was opened from, for a job; "": none. Lesson 109.
	HandedOffFrom string
}

// Title is what a list shows of a session: its name, if it was named;
// else its first message.
func (i ThreadInfo) Title() string {
	if i.Name != "" {
		return i.Name
	}
	return i.Preview
}

// ThreadPage is a page of a list.
type ThreadPage struct {
	Items []ThreadInfo
	// Next, if not "", is the cursor of the page after.
	Next string
}

// Info is the ThreadInfo of an index's row.
func Info(r state.Row) ThreadInfo {
	created, _ := time.Parse(time.RFC3339Nano, r.CreatedAt)
	return ThreadInfo{ID: r.ID, Path: r.RolloutPath, Preview: r.Title, Cwd: r.Cwd,
		Provider: r.ModelProvider, Source: r.Source, Model: r.Model,
		CreatedAt: created, UpdatedAt: r.UpdatedAt, Archived: r.Archived, HandedOffFrom: r.HandedOffFrom}
}

// listCursor is where a list goes on: after the session it names, the
// last of a page, sorted by sort. Not a count of the sessions before it:
// a list changes between two pages, as sessions start, are written to or
// removed, and the session at a count moves. The time and id of the last
// one shown still say where it was: each page after it lists the ones
// older than it, none again and none missed, the list changing or not.
// Codex's cursor is the same pair, of a timestamp and an id (rollout's
// list.rs: Cursor).
type listCursor struct {
	Sort SortKey   `json:"sort"`
	At   time.Time `json:"at"`
	ID   string    `json:"id"`
}

func (c listCursor) String() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func parseListCursor(s string, sort SortKey) (*listCursor, error) {
	if s == "" {
		return nil, nil
	}
	var c listCursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, &c) != nil || c.ID == "" {
		return nil, fmt.Errorf("%w: %q", ErrInvalidCursor, s)
	}
	if c.Sort != sort {
		return nil, fmt.Errorf("%w: it is of a list sorted by %s", ErrInvalidCursor, c.Sort)
	}
	return &c, nil
}

func (p ListParams) sort() SortKey {
	if p.Sort == "" {
		return CreatedAt
	}
	return p.Sort
}

func (p ListParams) size() int {
	switch {
	case p.PageSize <= 0:
		return DefaultPageSize
	case p.PageSize > MaxPageSize:
		return MaxPageSize
	}
	return p.PageSize
}

// at is the time a session is sorted by.
func at(i ThreadInfo, key SortKey) time.Time {
	if key == UpdatedAt {
		return i.UpdatedAt
	}
	return i.CreatedAt
}

// newer compares a and b for a list sorted by key: newest first, and by
// id, the greater first, for the same time.
func newer(key SortKey) func(a, b ThreadInfo) int {
	return func(a, b ThreadInfo) int {
		if c := at(b, key).Compare(at(a, key)); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	}
}

// PageThreads is a page of all, the sessions of a store: those p keeps,
// sorted, after p's cursor. A store that has its sessions at hand lists
// them with it.
func PageThreads(all []ThreadInfo, p ListParams) (*ThreadPage, error) {
	keep, err := sorted(all, p)
	if err != nil {
		return nil, err
	}
	page := &ThreadPage{Items: keep}
	if n := p.size(); len(keep) > n {
		page.Items = keep[:n]
		page.Next = cursorAfter(keep[n-1], p.sort())
	}
	return page, nil
}

// cursorAfter is the cursor of the list after i, sorted by key.
func cursorAfter(i ThreadInfo, key SortKey) string {
	return listCursor{Sort: key, At: at(i, key), ID: i.ID}.String()
}

// sorted are the sessions of all p keeps, sorted, after p's cursor: all
// of them, not a page.
func sorted(all []ThreadInfo, p ListParams) ([]ThreadInfo, error) {
	key := p.sort()
	if key != CreatedAt && key != UpdatedAt {
		return nil, fmt.Errorf("threadstore: no such sort: %q", key)
	}
	c, err := parseListCursor(p.Cursor, key)
	if err != nil {
		return nil, err
	}
	var keep []ThreadInfo
	for _, i := range all {
		if i.Archived != p.Archived || (p.Cwd != "" && i.Cwd != p.Cwd) || (p.Provider != "" && i.Provider != p.Provider) ||
			(p.Title != "" && !strings.Contains(i.Title(), p.Title)) || (p.Name != "" && i.Name != p.Name) ||
			(p.HandedOffFrom != "" && i.HandedOffFrom != p.HandedOffFrom) {
			continue
		}
		if c != nil && newer(key)(ThreadInfo{ID: c.ID, CreatedAt: c.At, UpdatedAt: c.At}, i) >= 0 {
			continue // not after the cursor
		}
		keep = append(keep, i)
	}
	slices.SortFunc(keep, newer(key))
	return keep, nil
}

// infos are the ThreadInfos of rows, with their names, by id.
func infos(rows []state.Row, names map[string]string) []ThreadInfo {
	out := make([]ThreadInfo, len(rows))
	for i, r := range rows {
		out[i] = Info(r)
		out[i].Name = names[r.ID]
	}
	return out
}

// errNoName: the name given is nothing but spaces. Codex's words.
var errNoName = errors.New("thread name must not be empty")

// infoOf is the ThreadInfo of session id, kept as lines: Memory's. It
// was last written to when its last line was.
func infoOf(id string, lines []rollout.Line) ThreadInfo {
	i := Info(state.RowOf(lines))
	i.ID = id
	if len(lines) > 0 {
		i.UpdatedAt, _ = time.Parse(time.RFC3339Nano, lines[len(lines)-1].Timestamp)
	}
	return i
}
