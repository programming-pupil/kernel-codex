// Package spend keeps what a session has used: every request it sent, what
// each was billed, and which of them nobody can say it of. Lesson 89.
//
// How big the next request is (package tokencount) is a guess, made from the
// last reply alone, and being off by a little does no harm. This is an
// account. Every request counts, for each is billed for the whole
// conversation again; what one leaves out stays out; and what is not known is
// said not to be, never put down as 0.
package spend

import (
	"cmp"
	"maps"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Purpose is what a request was for.
type Purpose string

const (
	Turn   Purpose = "turn"   // a turn asked the model
	Warmup Purpose = "warmup" // sent ahead of the user's words: no reply (Lesson 33)
	Search Purpose = "search" // a search the session asked for itself (Lesson 64)
	Image  Purpose = "image"  // a picture (Lesson 69)
	// Compact: a summary of the conversation, to take its place. It is the size of
	// the conversation, and answers nothing the user asked: what it costs is worth
	// seeing apart. Lesson 95.
	Compact Purpose = "compact"
	// Ahead: one that was written while the turn went on, whether it was put to use or not.
	// Lesson 104.
	Ahead Purpose = "compact_ahead"
	// Idle: one that was written while nobody was there. Whether it was worth it, only they can
	// tell who look at how often they came back too late: so it is apart from the others. Lesson
	// 105.
	Idle Purpose = "compact_idle"
	// Handoff: what another session needs for a job was written down. It is as large as the one
	// for a summary, and this session goes on as it was. Lesson 109.
	Handoff Purpose = "handoff"
)

// Counts are what the server counted of one request, or of several added up.
//
// They overlap: Input holds Cached, Written and Pictures, Output holds
// Reasoning. Adding all of them up counts some of it twice.
type Counts struct {
	Input     int64 // everything sent
	Cached    int64 // of Input: read before, and kept
	Written   int64 // of Input: read now, and kept, for half an hour or for twelve
	Written12 int64 // of Written: kept for twelve hours, which costs more
	Pictures  int64 // of Input: pictures, where they have a price of their own
	Output    int64 // everything written
	Reasoning int64 // of Output: the thinking
	Searches  int64 // web searches the server ran for the reply: so much each
}

// Total is Input and Output: what total_tokens says of one request.
func (c Counts) Total() int64 { return c.Input + c.Output }

func (c *Counts) add(d Counts) {
	c.Input += d.Input
	c.Cached += d.Cached
	c.Written += d.Written
	c.Written12 += d.Written12
	c.Pictures += d.Pictures
	c.Output += d.Output
	c.Reasoning += d.Reasoning
	c.Searches += d.Searches
}

// Of is what u says, nil if it says nothing: there is no usage, or one of
// zeros, which some servers send in place of none. A count below zero is a
// server's mistake, and taken for zero: taken as it is, it would take away
// from what other requests used.
func Of(u *codexapi.Usage) *Counts {
	if u == nil {
		return nil
	}
	c := &Counts{
		Input:     int64(max(u.InputTokens, 0)),
		Cached:    int64(max(u.InputTokensDetails.CachedTokens, 0)),
		Written:   int64(max(u.InputTokensDetails.CacheWriteTokens, 0)),
		Output:    int64(max(u.OutputTokens, 0)),
		Reasoning: int64(max(u.OutputTokensDetails.ReasoningTokens, 0)),
	}
	c.Written12 = min(int64(max(u.InputTokensDetails.CacheWriteDetails.TTL12h, 0)), c.Written)
	if c.Total() == 0 {
		return nil
	}
	return c
}

// Entry is one request sent.
type Entry struct {
	Turn string // the turn it was sent in; "": none
	For  Purpose
	// Provider is who was asked, by the id the config has for it; "": OpenAI.
	Provider string
	Model    string
	Tier     string // the service tier that served it: "default", "fast", "flex"… "": not said
	Counts   *Counts
	Unsaid   string // why Counts is nil: "stopped", "cut off"…
	Guess    Counts // when Counts is nil: about what was sent, and what came back
	Dropped  bool   // its turn was dropped since (a rollback, Lesson 46): it is paid for all the same
}

// Kind is what requests are added up by: those of one Kind have one price.
type Kind struct {
	Provider, Model, Tier string
	// Long: a request to OpenAI with more than LongInput tokens of input. All
	// of it costs more then, the output too: so it is for each request to
	// say, and a sum of many cannot.
	Long bool
}

// LongInput is the most input a request may have at the usual price, what is
// read from the cache included (the pricing page, read 2026-12-30).
const LongInput = 272_000

// Tally is what the requests of one Kind used, and how many they were.
type Tally struct {
	Counts
	Requests int
}

// Account is every request of a session, added up. The zero value is one
// with none. It is not safe for concurrent use; a copy (Clone) is its own.
type Account struct {
	// Kinds are the requests the server gave counts of, by what they cost.
	Kinds map[Kind]Tally
	// Billed is how many those are.
	Billed int
	// Unsaid is how many it gave none of, by why; Guess, about what those
	// used: not in Kinds, for nobody has counted it.
	Unsaid map[string]int
	Guess  Counts
}

// Add puts e in the account.
func (a *Account) Add(e Entry) {
	if e.Counts == nil {
		if a.Unsaid == nil {
			a.Unsaid = map[string]int{}
		}
		a.Unsaid[cmp.Or(e.Unsaid, "not said")]++
		a.Guess.add(e.Guess)
		return
	}
	if a.Kinds == nil {
		a.Kinds = map[Kind]Tally{}
	}
	from := cmp.Or(e.Provider, OpenAI)
	k := Kind{from, e.Model, e.Tier, from == OpenAI && e.Counts.Input > LongInput}
	c := a.Kinds[k]
	c.add(*e.Counts)
	c.Requests++
	a.Kinds[k] = c
	a.Billed++
}

// Sum is all the counts there are, whatever they cost.
func (a Account) Sum() Counts {
	var sum Counts
	for _, c := range a.Kinds {
		sum.add(c.Counts)
	}
	return sum
}

// Requests is how many requests there were, those with no counts among them.
func (a Account) Requests() int { return a.Billed + a.UnsaidCount() }

// UnsaidCount is how many requests the server gave no counts of.
func (a Account) UnsaidCount() int {
	n := 0
	for _, m := range a.Unsaid {
		n += m
	}
	return n
}

// Models are the kinds in the account, in the order of their names.
func (a Account) Models() []Kind {
	return slices.SortedFunc(maps.Keys(a.Kinds), func(x, y Kind) int {
		if c := cmp.Or(cmp.Compare(x.Provider, y.Provider), cmp.Compare(x.Model, y.Model), cmp.Compare(x.Tier, y.Tier)); c != 0 {
			return c
		}
		if x.Long == y.Long {
			return 0
		}
		if y.Long {
			return -1
		}
		return 1
	})
}

// Clone is a copy of a: what is added to one is not in the other.
func (a Account) Clone() Account {
	a.Kinds, a.Unsaid = maps.Clone(a.Kinds), maps.Clone(a.Unsaid)
	return a
}
