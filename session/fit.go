package session

import (
	"sync"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: how much the model gets of what a tool returns goes by how much room there is.
//
// To tell the model does not do it. Told that about 9,200 tokens were left, gpt-6-luna had a file
// of 40,000 printed whole, 4 times of 4, and so it did told nothing, 4 of 4 (2026-12-31). What it
// did not know is how big the file was: where "wc -c" had shown that, it read parts, 5 of 5, told
// or not. Told to look first, it did, and printed it all in the same command. The program knows
// both numbers, once the output is there. So it is cut to what fits: the rest is in a file
// (Lesson 92), and after an output that was cut, the model searches, 3 times of 3.
//
// What happens otherwise: an output comes in that is over the line all by itself, and the
// conversation is made short before the turn's model has read it once. It is not lost: whoever
// writes the summary has it in front of them, unless even that request does not fit, and then its
// middle is left out (Lesson 97). So this helps where a part of the output is enough: a question
// that one search answers took 2 requests and no summary, instead of 3 with one. It is in the way
// where all of it has to be read: that went on in small pieces, each a request in a full window,
// and took longer than to make the conversation short at once. (Both in a window of 14,000 tokens,
// once each, gpt-6-luna, 2026-12-31.) That is why the feature is off.

// leastOutput is how many tokens of an output the model gets, however little room there is:
// enough to see what it is, and where all of it went.
const leastOutput = 1_000

// fitting is how much the model gets of each output of the calls in one reply.
type fitting struct {
	mu sync.Mutex
	// keeps is what the turn's model keeps of an output, if there is room: its catalog entry
	// says so (Lesson 91).
	keeps excerpt.Limit
	// tight: there is so little room that it matters. left is about how much is left then, after
	// all that was given.
	tight bool
	left  int64
	given map[string]excerpt.Limit // by the call's id
}

// begin starts anew, for the calls of the reply to a request with r remaining after it.
// coming: there will be room before that is used up.
func (f *fitting) begin(r compact.Remaining, coming bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tight, f.left, f.given = r.Known && !coming, r.Tokens, map[string]excerpt.Limit{}
}

// started gives the call id its part: half of what is left, and no more than the model keeps.
// So calls that run side by side get less one after the other, and all of them together never
// more than there is, but for what each gets at the least. It is called as each starts, in
// their order: which of them is done first changes nothing. Nobody knows yet how much each
// returns, so one with a line of output leaves no more to the next than one with a thousand.
func (f *fitting) started(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.tight {
		return
	}
	l := excerpt.Least(int(max(f.left/2, leastOutput)), f.keeps)
	f.given[id] = l
	f.left -= inTokens(l)
}

// of is how much the model gets of what the call id returned.
func (f *fitting) of(id string) models.TruncationPolicy {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.given[id]; ok {
		return l
	}
	return f.keeps
}

// short says whether that is less than the model keeps where there is room.
func (f *fitting) short(id string) bool {
	return inTokens(f.of(id)) < inTokens(f.keeps)
}

func inTokens(l excerpt.Limit) int64 {
	if l = excerpt.Set(l); l.Mode != models.Tokens {
		return l.Limit / 4
	}
	return l.Limit
}

// fit is begin for a request of m that is about to go, with r remaining after it.
func (tc *turnContext) fit(m models.Info, r compact.Remaining) {
	if tc.cfg.FitOutputs {
		// With a lot of room it does not matter whether more is coming, and it is work to find out.
		tc.fitted.begin(r, r.Tokens < 2*inTokens(tc.fitted.keeps) && tc.coming(m))
	}
}

// coming says whether there will be more room by the time the line is there, with nothing lost
// and nobody waiting: a summary is being written on the side, or is ready (Lessons 104 and 105);
// or old outputs can be made short, and that is enough (Lesson 101).
func (tc *turnContext) coming(m models.Info) bool {
	if tc.ahead.of(tc.window) != nil {
		return true
	}
	line := tc.cfg.AutoCompact.Line(m)
	if line.At == 0 || tc.short.noFile {
		return false
	}
	o, ok := tc.older(tc.whole.ForPrompt())
	if !ok {
		return false
	}
	last, tools := tc.last.get()
	return o.asCounted(o.look().Spares, last, tools) >= worthIt(line)
}

// cutsOf are cs, with a word on those that were cut to fit.
func (f *fitting) cutsOf(cs []engine.OutputCut) []engine.OutputCut {
	for i := range cs {
		cs[i].ToFit = f.short(cs[i].CallID)
	}
	return cs
}
