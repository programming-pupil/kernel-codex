package session

import (
	"errors"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 97: the request that asks for a summary is made to fit the window. What it
// has to do without is compact.Fit's to say. Here is how much room there is.

// replyRoom is how many tokens of a window are left for the summary, and for what the
// model thinks before it. Of a large window, the 5% that no input gets
// (models.Info.UsableContextWindow) are more than that. The longest reply with a summary
// in this lesson had 2,461, thinking and all. A window so small that an eighth of it does
// not do has the reply cut short.
func replyRoom(window int64) int64 { return min(4_000, window/8) }

// squeeze is a request for a summary that has to fit.
type squeeze struct {
	all     []codexapi.Item // the conversation, as it would go out
	besides int64           // about how many tokens go with it: the tools, and what asks
	// scale is how many tokens of the server's one of tokencount's is, in percent, 100 at
	// least: where the server counted more than kcodex makes of the same, so it will here.
	scale int64
	// room is how many tokens the request may have, as tokencount counts; 0: all it has.
	room int64

	left compact.LeftOut // what it does without now
	news bool            // that is something else than before
	size tokencount.Size // about how big it is
}

// newSqueeze is the request for a summary of items, to model m, with ask at its end, and
// tools beside it: not those that items tell of (Lesson 85). asked is about how big it is,
// as the server counts.
func newSqueeze(m models.Info, items []codexapi.Item, tools []codexapi.Tool, ask compact.Request, asked tokencount.Size) *squeeze {
	ask.Left = compact.LeftOut{Steps: 1, Calls: 1, Outputs: 1, Pictures: 1, Messages: 1} // for the most that it may say
	q := &squeeze{all: items, besides: tokencount.Tools(tools) + tokencount.Item(ask.Message(nil)), scale: 100, size: asked}
	if n := tokencount.Items(items) + tokencount.Tools(tools); n > 0 {
		q.scale = max(100, asked.Total()*100/n)
	}
	w := m.ResolvedContextWindow()
	if room := min(m.UsableContextWindow(), w-replyRoom(w)); asked.Total()+tokencount.Item(ask.Message(nil)) > room {
		q.room = room * 100 / q.scale // else it fits, by the server's own count
	}
	return q
}

// ErrNoRoomToAsk: the request for the summary cannot be made to fit: what has to be in it
// is too much by itself.
var ErrNoRoomToAsk = errors.New("there is no room to ask for a summary: the tools, the instructions and an earlier summary alone take all of the window")

// fit is what goes out of the conversation. It says in q what that does without.
func (q *squeeze) fit() ([]codexapi.Item, error) {
	items, was := q.all, q.left
	q.left = compact.LeftOut{}
	if q.room > 0 {
		fitted, left, ok := compact.Fit(items, q.room-q.besides)
		if !ok {
			return nil, ErrNoRoomToAsk
		}
		items, q.left = fitted, left
	}
	if q.news = q.left.Any() && q.left != was; q.left.Any() {
		q.size = tokencount.Size{Estimated: (tokencount.Items(items) + q.besides) * q.scale / 100, Window: q.size.Window}
	}
	return items, nil
}
