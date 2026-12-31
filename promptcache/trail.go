package promptcache

import (
	"encoding/json"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// What the server keeps, and for how long, as OpenAI's guide has it for
// GPT-5.6 and later (developers.openai.com/api/docs/guides/prompt-caching,
// read 2026-12), and as gpt-6-luna did it when Lesson 77 tried:
//
//   - What is kept of a request ends at one place, its breakpoint: after
//     the last message of the user's, or after the last of the tool outputs
//     in a row, whichever comes later. A model's message is no such place,
//     nor is a developer's after the opening.
//   - The next request is read from the cache up to a breakpoint kept
//     before, if all of it up to there is the same, and if one of its own
//     messages ends there too. So a word more at the end of the last
//     message loses that message, and what was before it is read from the
//     breakpoint before that: not up to the word.
//   - The guide says a shared opening is not kept by itself: two sessions
//     that start alike and ask different things have nothing in common.
//     In Lesson 77 it was, two times in three.
//   - Under MinTokens nothing is kept.
//   - It is kept at least 30 minutes from when it was last used, on one
//     machine: a request that lands on another finds nothing. A hit is
//     likely, never owed.
//
// Trail works these out for a conversation as it goes.

// MinTokens is how long a beginning has to be to be kept, in tokens. What
// OpenAI puts before it does not count.
const MinTokens = 1024

// lookBack is how many messages back from its breakpoint a request is
// looked up.
const lookBack = 20

// harmless are the fields of the request that are no part of what the
// cache is kept under: how the reply is to be delivered, how long to keep
// it, and what the model may do this time with the tools it has read of.
// All others are taken to matter: most do (the guide's table, and Lessons
// 24, 47, 49, 65, 67), and of one nobody has tried it is the safer guess.
var harmless = []string{"stream", "store", "previous_response_id", "prompt_cache_options", "tool_choice"}

// Breaks reports whether a request with another value for the field called
// name (Setting.Name) finds nothing in the cache.
func Breaks(name string) bool { return !slices.Contains(harmless, name) }

// Opening is how many items input opens with in the developer's voice: the
// tools, if they are in the input (Responses Lite), and the instructions.
func Opening(input []codexapi.Item) int {
	n := 0
	for n < len(input) && input[n].Role == "developer" {
		n++
	}
	return n
}

// Breakpoint is where what the server keeps of a request ends: how many
// items of its input come before. 0: nowhere.
func Breakpoint(input []codexapi.Item) int {
	if ends := endings(input); len(ends) > 0 {
		return ends[len(ends)-1]
	}
	return Opening(input)
}

// endings are the places of input a breakpoint may be, but for the end of
// its opening: each is how many items come before.
func endings(input []codexapi.Item) []int {
	var ends []int
	for i, it := range input {
		if it.Type == "message" && it.Role == "user" || isOutput(it) && (i+1 == len(input) || !isOutput(input[i+1])) {
			ends = append(ends, i+1)
		}
	}
	return ends
}

func isOutput(it codexapi.Item) bool {
	switch it.Type {
	case "function_call_output", "custom_tool_call_output", "tool_search_output":
		return true
	}
	return false
}

// lookups are the places where a request with this input is looked up.
func lookups(input []codexapi.Item) []int {
	ends := endings(input)
	return append(ends[max(0, len(ends)-1-lookBack):], Opening(input))
}

// Reached is up to where the server finds input in its cache once the item
// at i is another than it was, all before it is as it was, and every
// request of the conversation so far was kept: how many items come before.
// It is the last breakpoint before i, if that is one of the last few, and
// else the end of the opening. Lesson 101.
func Reached(input []codexapi.Item, i int) int {
	n := 0
	for _, end := range lookups(input) {
		if end <= i {
			n = max(n, end)
		}
	}
	return n
}

// Trail follows the requests of a conversation, and says of each what the
// server may have kept of it: Next before it is sent, Replied once its
// reply is whole. It knows of no other session's. The zero Trail is ready.
type Trail struct {
	kept []kept
}

// kept is what the server may have of one request.
type kept struct {
	n   int
	req codexapi.ResponsesRequest
	end int // its breakpoint
	// most and least are how many tokens that may be; both 0: not known.
	most, least int
}

// Step is what a Trail knows of a request before it is sent.
type Step struct {
	// N numbers the requests, from 1.
	N int
	// From is the request the server may have this one's beginning from,
	// and Items how many items that beginning is; 0 and 0 if there is none.
	From, Items int
	// Most and Least are how many tokens the beginning is: the usage of From
	// says how many its whole input was, and what it had after its
	// breakpoint is no more tokens than bytes. Both are 0 if not known.
	Most, Least int
	// Short is set if there is a beginning, and it is under MinTokens.
	Short bool
	// Diff is how the request differs from the one before it.
	Diff Diff
	// Broke is set if it cannot be read up to the breakpoint of the one
	// before it, and has to go back further, or to the start. Diff says
	// why: a setting that Breaks, else the item after Diff.Same.
	Broke bool
}

// Next is what the server may have of req. The conversation goes on from
// it once Replied is called.
func (t *Trail) Next(req codexapi.ResponsesRequest) Step {
	s := Step{N: len(t.kept) + 1}
	at := lookups(req.Input)
	for i := len(t.kept) - 1; i >= 0; i-- {
		k := t.kept[i]
		d := Compare(k.req, req)
		usable := !slices.ContainsFunc(d.Settings, func(c Setting) bool { return Breaks(c.Name) })
		reached := usable && k.end <= d.Same && slices.Contains(at, k.end)
		if i == len(t.kept)-1 {
			s.Diff, s.Broke = d, !reached
		}
		if reached && k.end > s.Items {
			s.From, s.Items, s.Most, s.Least = k.n, k.end, k.most, k.least
		}
		if open := Opening(k.req.Input); usable && open <= d.Same && open > s.Items && slices.Contains(at, open) {
			s.From, s.Items, s.Most, s.Least = k.n, open, 0, 0
		}
	}
	if s.Most > 0 && s.Most < MinTokens {
		s.Short = true
	}
	return s
}

// Replied notes that req was answered, and with what usage; nil if the
// reply did not say.
func (t *Trail) Replied(req codexapi.ResponsesRequest, u *codexapi.Usage) {
	k := kept{n: len(t.kept) + 1, req: req, end: Breakpoint(req.Input)}
	if u != nil {
		k.most, k.least = u.InputTokens, u.InputTokens-afterMessage
		for _, it := range req.Input[k.end:] {
			b, err := json.Marshal(it)
			if err != nil {
				continue
			}
			k.least -= len(b)
		}
		k.least = max(k.least, 1)
	}
	t.kept = append(t.kept, k)
}

// afterMessage is more than the tokens the server puts between the last
// message and the reply, which are input too, and after the breakpoint: 3
// each time it was seen (Lesson 77).
const afterMessage = 8

// Verdict is how the usage of a reply fits what was to be expected.
type Verdict int

const (
	// Expected: the server read from its cache what it could have kept.
	Expected Verdict = iota
	// Less: it had less than it could have, or nothing. The request is not
	// to blame: another machine got it, or it was kept too long ago.
	Less
	// More: it had more. A request this Trail knows nothing of began the
	// same: another session's, or one before the program started.
	More
)

// Judge is how u, the usage of the reply, fits s.
func (s Step) Judge(u *codexapi.Usage) Verdict {
	read := u.InputTokensDetails.CachedTokens
	switch {
	case s.Items == 0 || s.Short:
		if read > 0 {
			return More
		}
	case s.Most == 0: // the opening: nobody said how long it is
		if read == 0 {
			return Less
		}
	case read < s.Least:
		return Less
	case read > s.Most:
		return More
	}
	return Expected
}

// Rates are what the tokens of the input cost that are Read from the cache
// and that are kept in it (Write), each for the price of one that is
// neither. They are three prices, one for each part of the input: keeping
// is not paid on top.
type Rates struct {
	Read, Write float64
}

// readCheaper are the models that read from the cache at a twentieth, not a
// tenth (the guide, read 2026-12).
var readCheaper = []string{"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-6.1-terra"}

// RatesOf are the rates of a model of OpenAI's, GPT-5.6 or later, for what
// is kept for ttl: "", or TTL30m, or TTL12h. (Models before them do not
// count what they keep: it costs what other input does.)
func RatesOf(model, ttl string) Rates {
	r := Rates{Read: 0.1, Write: 1.25}
	if slices.Contains(readCheaper, model) {
		r.Read = 0.05
	}
	if ttl == TTL12h {
		r.Write = 2.5
	}
	return r
}

// How long the server is to keep what it reads, at least
// (Config.CacheTTL). Codex's PromptCacheTtl (protocol/src/turn_input.rs).
const (
	TTL30m = "30m" // what it does if it is not told
	TTL12h = "12h"
)

// Billed is what the input of u costs, in tokens that are neither read from
// the cache nor kept.
func (r Rates) Billed(u *codexapi.Usage) float64 {
	read, written := u.InputTokensDetails.CachedTokens, u.InputTokensDetails.CacheWriteTokens
	return float64(u.InputTokens-read-written) + r.Read*float64(read) + r.Write*float64(written)
}
