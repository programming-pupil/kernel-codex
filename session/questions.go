package session

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 62: which questions the user has yet to answer, of those the
// model did not wait for. No list of them is kept: the history says it.
// The call that asked is in it, and so is the user's reply, which names
// the question. So whatever is done to the history, the answer to "what is
// open?" is right for it: a session resumed asks again what was not
// answered, one rolled back to before the question does not, and a fork
// has its own.
//
// In Codex the client keeps them. In the TUI the panel closes when the
// turn is over (tui/src/bottom_pane/questions.rs, take_question_drafts),
// and a session resumed shows none.

// Questions are the questions the session's history leaves open, oldest
// first: asked with request_user_input_async, not answered, and with
// nothing else said by the user since. Something else said is what they
// had to say: Codex's TUI drops its open questions then too.
func (r *Restored) Questions() []ask.Posted { return openQuestions(r.items) }

func openQuestions(items []codexapi.Item) []ask.Posted {
	calls := map[string]codexapi.Item{}
	var open []ask.Posted
	for _, it := range items {
		switch {
		case it.IsToolCall():
			calls[it.CallID] = it
		case it.IsToolOutput():
			open = append(open, tools.PostedBy(calls[it.CallID], it.Output)...)
		case it.Type == "message" && it.Role == "user":
			if rs, ok := userinput.Replies(it.Content); ok {
				open = slices.DeleteFunc(open, func(q ask.Posted) bool {
					return slices.ContainsFunc(rs, func(r ask.Reply) bool { return r.ID == q.ID })
				})
			} else if !byKcodex(it.Content) {
				open = nil
			}
		}
	}
	return open
}

// byKcodex says whether a user message is one kcodex wrote in the user's
// place: that a turn was stopped, that a command of theirs ran. Neither is
// something they said.
func byKcodex(content []codexapi.ContentPart) bool {
	if len(content) != 1 {
		return false
	}
	return slices.ContainsFunc([]fragment.Kind{fragment.TurnAborted, fragment.UserShell}, func(k fragment.Kind) bool {
		return strings.HasPrefix(content[0].Text, fragment.Of(k).Open+"\n")
	})
}
