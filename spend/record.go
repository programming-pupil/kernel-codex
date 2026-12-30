package spend

import (
	"encoding/json"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// RecordLine is a request in a session's file: a line for each, those the
// server said nothing of too. Codex's token_usage_record, which it writes of
// those with a usage only, and without the model: a session that changed its
// model cannot be priced from its file (its next version adds the model).
const RecordLine = "token_usage_record"

// record is the payload of a RecordLine: Codex's names, for what Codex has.
type record struct {
	Thread   string  `json:"thread_id"` // whose request: a fork's file may hold another session's
	Turn     string  `json:"turn_id,omitempty"`
	Usage    *Usage  `json:"usage"` // null: not said
	Purpose  Purpose `json:"purpose"`
	Provider string  `json:"model_provider,omitempty"`
	Model    string  `json:"model,omitempty"`
	Tier     string  `json:"service_tier,omitempty"`
	Searches int64   `json:"web_searches,omitempty"`
	Unsaid   string  `json:"unsaid,omitempty"`
	Guess    *Usage  `json:"guess,omitempty"`
	Dropped  bool    `json:"rolled_back,omitempty"`
}

// Usage is Counts as a file has them, with Codex's names (TokenUsage).
type Usage struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Written   int64 `json:"cache_write_input_tokens"`
	Written12 int64 `json:"cache_write_12h_input_tokens,omitempty"`
	Pictures  int64 `json:"image_input_tokens,omitempty"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
	Total     int64 `json:"total_tokens"`
}

// Usage is c as a file has it.
func (c Counts) Usage() Usage {
	return Usage{Input: c.Input, Cached: c.Cached, Written: c.Written, Written12: c.Written12, Pictures: c.Pictures,
		Output: c.Output, Reasoning: c.Reasoning, Total: c.Total()}
}

func (u Usage) counts() Counts {
	return Counts{Input: u.Input, Cached: u.Cached, Written: u.Written, Written12: u.Written12, Pictures: u.Pictures,
		Output: u.Output, Reasoning: u.Reasoning}
}

// Line is e as a line of the file of session id.
func Line(id string, e Entry) rollout.Item {
	r := record{Thread: id, Turn: e.Turn, Purpose: e.For, Provider: e.Provider, Model: e.Model, Tier: e.Tier, Unsaid: e.Unsaid, Dropped: e.Dropped}
	if e.Counts != nil {
		u := e.Counts.Usage()
		r.Usage, r.Searches = &u, e.Counts.Searches
	} else if e.Guess != (Counts{}) {
		u := e.Guess.Usage()
		r.Guess = &u
	}
	return rollout.Item{Type: RecordLine, Payload: r}
}

// Reader reads the requests a session sent back from the lines of its
// history, in their order: a line at a time (Read).
//
// The lines may be those of more than one session: a fork's history starts
// with another's (Lesson 45). What that one sent, it sent; the fork has not
// paid for it. Codex goes on from the other's total: a fork just made says
// it has used what the other one has.
type Reader struct {
	id    string // whose requests
	owner string // whose lines these are, by the last session_meta
	model string // the last turn's

	provider string // the one the session was started with
}

// NewReader reads the requests of session id.
func NewReader(id string) *Reader { return &Reader{id: id, owner: id} }

// Read is the request that l says the session sent, if it says one.
//
// Before Lesson 89 kcodex wrote a token_count for each whole reply, and
// nothing of the rest; it gave no total. Those lines are read as the
// requests they were; what was left out then stays left out. A token_count
// with a total comes after the RecordLine of the same request, and is not
// another.
func (r *Reader) Read(l rollout.Line) (Entry, bool) {
	switch l.Type {
	case rollout.SessionMetaLine:
		var m rollout.SessionMeta
		if json.Unmarshal(l.Payload, &m) == nil && m.ID != "" {
			r.owner, r.provider = m.ID, m.ModelProvider
		}
	case rollout.TurnContextLine:
		var c struct {
			Model string `json:"model"`
		}
		if json.Unmarshal(l.Payload, &c) == nil && c.Model != "" {
			r.model = c.Model
		}
	case RecordLine:
		var rec record
		if json.Unmarshal(l.Payload, &rec) != nil || rec.Thread != r.id {
			return Entry{}, false
		}
		e := Entry{Turn: rec.Turn, For: rec.Purpose, Provider: rec.Provider, Model: rec.Model, Tier: rec.Tier, Unsaid: rec.Unsaid, Dropped: rec.Dropped}
		if rec.Usage != nil {
			c := rec.Usage.counts()
			c.Searches = rec.Searches
			e.Counts = &c
		} else if rec.Guess != nil {
			e.Guess = rec.Guess.counts()
		}
		return e, true
	case rollout.EventMsgLine:
		var ev struct {
			Type string `json:"type"`
			Info struct {
				Total *json.RawMessage `json:"total_token_usage"`
				Last  *Usage           `json:"last_token_usage"`
			} `json:"info"`
		}
		if r.owner != r.id || json.Unmarshal(l.Payload, &ev) != nil || ev.Type != "token_count" || ev.Info.Total != nil || ev.Info.Last == nil {
			return Entry{}, false
		}
		c := ev.Info.Last.counts()
		if c.Total() == 0 {
			return Entry{}, false
		}
		return Entry{For: Turn, Provider: r.provider, Model: r.model, Counts: &c}, true
	}
	return Entry{}, false
}

// In are the requests that lines, the history of session id, say it sent.
func In(id string, lines []rollout.Line) []Entry {
	r := NewReader(id)
	var es []Entry
	for _, l := range lines {
		if e, ok := r.Read(l); ok {
			es = append(es, e)
		}
	}
	return es
}

// Dropped are the lines that keep, in the file of session id, what it sent
// in the lines of its history from the n-th on, which a rollback drops: the
// conversation goes back, the money does not. Codex's thread/revert goes on
// from the total that the history it keeps ends with, and what the turns it
// drops used is in no total any more.
func Dropped(id string, lines []rollout.Line, n int) []rollout.Item {
	r := NewReader(id)
	var its []rollout.Item
	for i, l := range lines {
		if e, ok := r.Read(l); ok && i >= n {
			e.Dropped = true
			its = append(its, Line(id, e))
		}
	}
	return its
}

// Sum is the account of es.
func Sum(es []Entry) Account {
	var a Account
	for _, e := range es {
		a.Add(e)
	}
	return a
}
