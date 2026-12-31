package session

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// spare takes tokens off what the last reply counted: what they were is not there any more.
func (l *lastTurn) spare(tokens int64) {
	if l.tokens > 0 {
		l.tokens = max(l.tokens-tokens, 1) // 0: nothing was counted
	}
}

// shorten is Restore's, for a line that says what was made short.
func (r *Restored) shorten(items []codexapi.Item, s rollout.Shortened) {
	for _, it := range s.Items() {
		if i := history.Answers(items, it.CallID); i >= 0 {
			items[i] = it
		}
	}
	r.last.spare(s.Tokens)
}
