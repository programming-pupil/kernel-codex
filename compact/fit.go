package compact

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 97: a conversation that is too long to be summed up. The request for the
// summary has all of it in it, so it is the longest one there is: if anything does not
// fit the window, it is this. Something has to be left out, of that one request. The
// conversation itself stays as it is until there is a summary.

// LeastOutput is how much of a tool's output is always left, in tokens, as long as the
// call it answers is: half of it from the start, half from the end.
const LeastOutput = 400

// LeftOut is what a request for a summary does without.
type LeftOut struct {
	Outputs  int   // of tools: the middle of each
	Pictures int   // all there were
	Steps    int   // the oldest: what the model wrote, its calls, and what those returned
	Calls    int   // that were in those
	Messages int   // of the user's: the middle of each
	Tokens   int64 // about how many tokens all of that was
}

// Fit is items in no more than room tokens, for the one request that asks for the
// summary, and what that leaves out; false if it cannot be done. items is not changed.
//
// Two ways are in use, both in Codex. One takes away the oldest item, asks, and if the
// server says that it is still too long, the next (core/src/compact.rs): 17 requests
// for a conversation of 36 items, and what goes is where the work began. The other
// puts a line in the place of the newest outputs, until it fits (core/src/
// compact_remote_history.rs). Of twelve questions about such a conversation, the
// summaries gpt-6-luna wrote answered five or six after the first, in three tries, and
// six after the second. With every output there, but the middle of the long ones left
// out, it was seven or eight, in five: as many as after it had read all of it. What a
// summary is made of is what was asked, said and decided, and how things ended; that is
// short. What is long is the middle of what tools returned, and of the three facts that
// were there, none was in a summary even when the model had read it.
//
// So in this order, each only if the one before is not enough:
//
//   - The middle of tools' outputs, of the longest the most (cutOutputs).
//   - Pictures.
//   - The oldest steps, whole: a call without its output is refused by the server.
//     What the user said in between stays. It is short, and without it the summary did
//     not know what the task was.
//   - The middle of what the user said.
//
// Where something is gone, it says so, there: the model told of it at the end alone
// would not know what it did not see.
func Fit(items []codexapi.Item, room int64) ([]codexapi.Item, LeftOut, bool) {
	var left LeftOut
	before := tokencount.Items(items)
	items = slices.Clone(items)
	if least(items) > room {
		items = withoutPictures(items, &left)
	}
	if least(items) > room {
		items = withoutOldest(items, room, &left)
	}
	cutOutputs(items, room, &left)
	if tokencount.Items(items) > room {
		cutMessages(items, room, &left)
	}
	after := tokencount.Items(items)
	left.Tokens = before - after
	return items, left, after <= room
}

// WithoutPictures is items with a line in the place of each picture, for a server that
// finds the request too long in bytes. What a picture takes of the window has nothing to
// do with that.
func WithoutPictures(items []codexapi.Item) ([]codexapi.Item, LeftOut) {
	var left LeftOut
	bare := withoutPictures(slices.Clone(items), &left)
	left.Tokens = tokencount.Items(items) - tokencount.Items(bare)
	return bare, left
}

// marker is about how many tokens it takes to say how much is gone, and itemShell what
// an item takes besides.
const marker, itemShell = 16, 8

// long says whether it is what a tool returned, or a command of the user's did: what
// may be cut.
func long(it codexapi.Item) bool {
	if it.IsToolOutput() || it.IsContextOutput() {
		return true
	}
	k, _ := fragment.KindOf(it)
	return k == fragment.UserShell
}

// atLeast is about how many tokens it takes, n as it is, once no more than limit of
// what was returned are left. It is a little too much, if anything: that is quicker to
// know than to cut it and see.
func atLeast(it codexapi.Item, n, limit int64) int64 {
	if !long(it) {
		return n
	}
	limit += marker + itemShell
	if n <= limit {
		return n
	}
	for _, p := range slices.Concat(it.Content, it.OutputParts) {
		if isPicture(p) {
			limit += tokencount.Item(codexapi.Item{Type: "message", Content: []codexapi.ContentPart{p}})
		}
	}
	return min(n, limit)
}

// least is about how many tokens items take with every output cut as far as it may be.
func least(items []codexapi.Item) (n int64) {
	for _, it := range items {
		n += atLeast(it, tokencount.Item(it), LeastOutput)
	}
	return n
}

// cut is it with no more than limit tokens of what was returned: its start and its end.
func cut(it codexapi.Item, limit int64) codexapi.Item {
	say := func(tokens int) string { return fmt.Sprintf("…%d tokens left out of this request…", tokens) }
	l := excerpt.InTokens(limit)
	switch it.Type {
	case "tool_search_output":
		return it.WithLoadedTools(nil) // what the tools were: the summary has no use for it
	case "message": // of a command the user ran
		r, _ := excerpt.Without(codexapi.Result{Parts: it.Content}, l, say)
		it.Content = r.Parts
	default:
		r, _ := excerpt.Without(codexapi.Result{Text: it.Output, Parts: it.OutputParts}, l, say)
		it.Output, it.OutputParts = r.Text, r.Parts
	}
	return it
}

// cutOutputs leaves out of the outputs in items what is too much for room, or as much as
// it may.
//
// From which one on? The server knows the start of the request from the ones before,
// and reads that at a tenth of the price, up to the first thing that is another. So the
// ones before some point stay as they were sent, and that point is as late as it can be.
// If what is too much came with the last round of calls, which is how a conversation
// under the line gets over the window, then nothing that was sent before is touched.
// What came in one round is cut together.
//
// And how much of each? As much as there is room for, and the same for all: short ones
// stay whole, and what the longest have too much, they lose.
func cutOutputs(items []codexapi.Item, room int64, left *LeftOut) {
	was := make([]int64, len(items))
	var full int64
	for i, it := range items {
		was[i] = tokencount.Item(it)
		full += was[i]
	}
	from, before := len(items), full // before: what the ones up to there take
	for small := full; from > 0 && small > room; {
		from--
		before -= was[from]
		small -= was[from] - atLeast(items[from], was[from], LeastOutput)
	}
	// What came in one round the server knows whole, or not at all.
	for from > 0 && long(items[from-1]) {
		from--
		before -= was[from]
	}
	size := func(limit int64) int64 {
		n := before
		for i, it := range items[from:] {
			n += atLeast(it, was[from+i], limit)
		}
		return n
	}
	limit, most := int64(LeastOutput), full
	for limit < most { // the largest that fits
		mid := (limit + most + 1) / 2
		if size(mid) <= room {
			limit = mid
		} else {
			most = mid - 1
		}
	}
	for i := from; i < len(items); i++ {
		if atLeast(items[i], was[i], limit) < was[i] {
			items[i] = cut(items[i], limit)
			left.Outputs++
		}
	}
}

// noPictureHere stands where a picture was.
const noPictureHere = "[a picture was here: left out of this request]"

func withoutPictures(items []codexapi.Item, left *LeftOut) []codexapi.Item {
	bare := func(parts []codexapi.ContentPart) []codexapi.ContentPart {
		if !slices.ContainsFunc(parts, isPicture) {
			return parts
		}
		parts = slices.Clone(parts)
		for i, p := range parts {
			if isPicture(p) {
				parts[i] = codexapi.TextPart(noPictureHere)
				left.Pictures++
			}
		}
		return parts
	}
	for i := range items {
		items[i].Content, items[i].OutputParts = bare(items[i].Content), bare(items[i].OutputParts)
	}
	return items
}

func isPicture(p codexapi.ContentPart) bool { return p.Type == "input_image" }

// stays says whether it is there whatever else goes: what somebody told the model. An
// earlier summary is among that. It is all there is of what was before. So is what the
// server made (Lesson 102).
func stays(it codexapi.Item) bool {
	k, _ := fragment.KindOf(it)
	return it.Type == "message" && it.Role != "assistant" && k != fragment.UserShell ||
		it.Type == "additional_tools" || it.Type == "configuration_update" || it.IsContextOutput() || it.IsSealed()
}

// withoutOldest is items without the oldest steps, as many as it takes for the rest to
// fit room. A step is what one reply of the model had in it, with what its calls
// returned, wherever that is.
func withoutOldest(items []codexapi.Item, room int64, left *LeftOut) []codexapi.Item {
	step := make([]int, len(items)) // which one an item is of; 0: none
	made := map[string]int{}        // a call's id: its step
	n, open := 0, false
	size := []int64{0} // of each step, at the least
	for i, it := range items {
		switch {
		case stays(it):
			open = false
			continue
		case it.IsToolOutput() && made[it.CallID] > 0:
			step[i], open = made[it.CallID], false
		default:
			if !open {
				n, open = n+1, true
				size = append(size, 0)
			}
			step[i] = n
			if it.IsToolCall() {
				made[it.CallID] = n
			}
		}
		size[step[i]] += atLeast(it, tokencount.Item(it), LeastOutput)
	}
	total := least(items)
	gone := 0
	for gone < n && total > room {
		gone++
		total -= size[gone]
		if gone == 1 {
			total += 5 * marker // what says so
		}
	}
	left.Steps = gone
	var out []codexapi.Item
	told := false
	for i, it := range items {
		if step[i] == 0 || step[i] > gone {
			out = append(out, it)
			continue
		}
		if it.IsToolCall() {
			left.Calls++
		}
		if !told {
			told = true
			out = append(out, codexapi.Item{}) // where they were: filled in once they are counted
		}
	}
	if i := slices.IndexFunc(out, func(it codexapi.Item) bool { return it.Type == "" }); i >= 0 {
		out[i] = fragment.New(fragment.LeftOut, fmt.Sprintf("\nFrom here on, what you wrote and did at first is left out of this request: %s. What the user said then is still here.\n", left.steps()))
	}
	return out
}

// cutMessages leaves out the middle of the longest messages of the user's.
func cutMessages(items []codexapi.Item, room int64, left *LeftOut) {
	limit, most := int64(leastCut), room
	size := func(limit int64) (n int64) {
		for _, it := range items {
			if m := tokencount.Item(it); userinput.ByUser(it) {
				n += min(m, limit)
			} else {
				n += m
			}
		}
		return n
	}
	for limit < most {
		mid := (limit + most + 1) / 2
		if size(mid) <= room {
			limit = mid
		} else {
			most = mid - 1
		}
	}
	for i, it := range items {
		if userinput.ByUser(it) && tokencount.Item(it) > limit {
			items[i] = userinput.Shorten(userinput.Theirs(it, noPictureHere), limit)
			left.Messages++
		}
	}
}

// Any says whether anything was left out.
func (l LeftOut) Any() bool { return l != LeftOut{} }

func (l LeftOut) steps() string {
	s := count(l.Steps, "reply", "replies")
	if l.Calls > 0 {
		s += fmt.Sprintf(", with %s and what they returned", count(l.Calls, "call", "calls"))
	}
	return s
}

// String says what was left out, in the middle of a sentence.
func (l LeftOut) String() string {
	var s []string
	if l.Steps > 0 {
		s = append(s, "the first "+l.steps())
	}
	if l.Outputs > 0 {
		s = append(s, "the middle of "+count(l.Outputs, "tool output", "tool outputs"))
	}
	if l.Pictures > 0 {
		s = append(s, count(l.Pictures, "picture", "pictures"))
	}
	if l.Messages > 0 {
		s = append(s, "the middle of "+count(l.Messages, "message of the user's", "messages of the user's"))
	}
	return strings.Join(s, "; ")
}

func count(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprint(n, " ", more)
}
