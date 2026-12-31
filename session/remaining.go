package session

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: how much more goes into the conversation is worked out here, and nowhere else.
// What the model is told, by a tool or without asking, how much of a tool's output it gets,
// and what the program hears (engine.RequestSent.Remaining), all come from it.

// remaining is how much more goes into the conversation of the turn, as it is now, on model m.
func (tc *turnContext) remaining(m models.Info) compact.Remaining {
	line, then := tc.goesUpTo(m)
	size := tc.size(m, nil)
	last, _ := tc.last.get()
	left, known := line.Above(tc.short.stays).Left(size.Total(), last.first)
	return compact.Remaining{Tokens: left, Known: known, Guessed: size.Estimated, Then: then}
}

// goesUpTo is where something is done about the length of a conversation with m, and what.
func (tc *turnContext) goesUpTo(m models.Info) (compact.Line, compact.Then) {
	if tc.cfg.AutoCompact.Off {
		return compact.Line{Window: m.UsableContextWindow()}, compact.Ends
	}
	return tc.cfg.AutoCompact.Line(m), compact.SummedUp
}

// tellRemaining is what to tell the model before a request, of how much more goes into the
// conversation, items: that it is little, once; and if there is a lot again after that, for the
// old outputs were made short (Lesson 101), or a model with a larger window goes on, that there
// is. false: nothing.
//
// It is not told each time. Codex did that from June 11th 2026, at 25, 50 and 75%, and stopped on
// the 21st: it made the prompt longer, and nobody was to do anything about it (pull request
// 29295). Nor is it told when there will be room before what is left is used up (coming): then it
// is not so, and by the next request it would have to be taken back.
//
// Whether it was told, the history says, and nothing else: so a session resumed or forked is not
// told twice, and one taken back to before that is told anew. A summary takes its place with the
// rest (since). Codex keeps it in memory: resumed, the model is told again.
func (tc *turnContext) tellRemaining(m models.Info, items []codexapi.Item) (codexapi.Item, bool) {
	if !tc.cfg.TellRemaining {
		return codexapi.Item{}, false
	}
	line, _ := tc.goesUpTo(m)
	r, little := tc.remaining(m), tc.cfg.AutoCompact.LeftToRemind(m, line)
	if !r.Known {
		return codexapi.Item{}, false
	}
	last := fragment.Last(items, fragment.ContextReminder)
	told := last >= 0 && last > fragment.Last(items, fragment.ContextRoom)
	switch {
	case told && r.Tokens > 2*little: // twice as much: else a few lines more or less have it say so again and again
		return fragment.RoomAgain(r.Tokens), true
	case told || r.Tokens > little || tc.coming(m):
		return codexapi.Item{}, false
	case r.Then == compact.Ends: // the entry's words are for a model that goes on
		return fragment.Low(fragment.LowEnds, r.Tokens), true
	}
	words, _ := fragment.LowWords(m, tc.tools(items).has) // what is wrong with the entry's, debug prompt-input says
	return fragment.Low(words.Text, r.Tokens), true
}
