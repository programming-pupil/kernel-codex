package session

import (
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
)

// Lesson 73: what a script says while nobody waits for it (notify) goes to
// the model with the next request, whichever turn makes it.

// notices is where the scripts' goroutines put what they say. While a turn
// runs, that is the turn's buffer; between turns it is kept here, for the
// next one. No turn is started for it: that is the user's to say, for it
// costs. Its zero value is ready.
//
// Codex keeps it too, between two turns, in a queue without an end. But what
// comes as a turn is ending there is lost, with a line in the log ("failed to
// inject", notify in core/src/tools/code_mode/delegate.rs).
type notices struct {
	mu   sync.Mutex
	turn *pendingInput // the running turn's, nil between turns
	kept []codexapi.Item
}

// put is what a script said. It never waits for long, and never loses it: a
// turn that has taken its last look does not take it any more, and the next
// one has it.
func (n *notices) put(it codexapi.Item) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.turn == nil || !n.turn.putQuietly(it) {
		n.kept = append(n.kept, it)
	}
}

// attach has what comes from now on go to p, a turn's that starts. It returns
// what came since the last one: that is older than what the user said now.
func (n *notices) attach(p *pendingInput) []codexapi.Item {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.turn = p
	return n.takeLocked()
}

// detach takes p's turn, which is over, off again, and empties p. What
// scripts said is kept for the next turn; the rest, input of the user's, is
// returned.
func (n *notices) detach(p *pendingInput) (input []codexapi.Item) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.turn = nil
	for _, it := range p.take() {
		if it.IsToolOutput() {
			n.kept = append(n.kept, it) // nothing is kept yet: a buffer that is not empty is not closed
		} else {
			input = append(input, it)
		}
	}
	return input
}

// take returns what is kept, and keeps it no longer.
func (n *notices) take() []codexapi.Item {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.takeLocked()
}

func (n *notices) takeLocked() []codexapi.Item {
	kept := n.kept
	n.kept = nil
	return kept
}

// recordNotices puts what scripts said into the history, for turn id, "" for
// none: then the session is closing, and no event says so. The loop calls it
// when no turn writes there.
//
// Only behind the output its call has (withCalls).
func (s *Session) recordNotices(id string, said []codexapi.Item) {
	if len(said) == 0 {
		return
	}
	for _, it := range withCalls(said, s.history.ForPrompt(), s.cfg.Load().UntrustedAsMessages) {
		s.record(it)
		if id != "" {
			s.deliver(Event{ID: id, Msg: TurnEvent{engine.InputRecorded{Item: it}}})
		}
	}
}

// withCalls is came for a conversation that has items: what a script said is one more
// output of the call that started it, and the API refuses an output without its call,
// then and in every request after it.
//
// If the conversation was made short, that call may be gone, and the script goes on
// (Lesson 99). The model knows it by its number (worldstate.Started), which is in
// what it said too (codexapi.ScriptNotice). So that comes as the output of a tool that
// nobody called, or as a message (asMessages, Config.UntrustedAsMessages). Until then
// it was dropped, and the last line of a script that says it is done is often all
// there is to go by. Codex drops it (remove_orphan_outputs, core/src/context_manager/
// normalize.rs).
//
// Else a turn that was left behind never recorded the call (Lesson 11): the model
// knows of no such script, and is not told of it.
func withCalls(came, items []codexapi.Item, asMessages bool) []codexapi.Item {
	short := compact.Last(items) >= 0
	var out []codexapi.Item
	for _, it := range came {
		if it.IsToolOutput() && !slices.ContainsFunc(items, func(o codexapi.Item) bool { return o.IsToolOutput() && o.CallID == it.CallID }) {
			if _, _, ok := it.Notice(); !ok || !short {
				continue
			}
			it = hostcontext.Untrusted(fragment.ScriptSays, it.Result().String(), asMessages)
		}
		out = append(out, it)
	}
	return out
}

// follows is items, a conversation that was made short, and came after it, what was said since
// then: with the calls that are in came itself, and those that are gone. Lesson 104.
func follows(items, came []codexapi.Item, asMessages bool) []codexapi.Item {
	all := slices.Concat(items, slices.DeleteFunc(slices.Clone(came), func(it codexapi.Item) bool {
		_, _, notice := it.Notice()
		return notice
	}))
	return slices.Concat(items, withCalls(came, all, asMessages))
}

// came is what came in while the turn ran, for its next request.
func (tc *turnContext) came() []codexapi.Item {
	came := tc.pending.take()
	if !slices.ContainsFunc(came, codexapi.Item.IsToolOutput) {
		return came
	}
	return withCalls(came, tc.history.ForPrompt(), tc.cfg.UntrustedAsMessages)
}
