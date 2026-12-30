package session

import (
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 97: the request that asks for a summary is made to fit the window. What it
// has to do without is compact.Fit's to say. Here is how much room there is, and what
// to do when the server finds that it was not enough.

// squeezes is how large the request may be, in percent of the first that the server
// found too long, each time it says so again; after the last, that is that. Codex leaves
// out one item more each time, and has no last time: with a server that says so whatever
// it gets, that is a request for every item there is (openai/codex#71608).
//
// The first is for a guess that was a little short. The others are for a window that is
// not what kcodex takes it for, and by how much nobody knows: three steps get down to a
// quarter.
var squeezes = []int64{80, 50, 25}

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
	bare bool // it goes without pictures

	refusals int   // how often the server found it too long
	before   int   // of those, one of the turn's, before any of these went out
	first    int64 // how many tokens it had the first time
	err      error // what the server said last
	last     int64 // how big that one was, as the server counts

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
	if q.bare {
		items, q.left = compact.WithoutPictures(items)
	}
	if q.room > 0 {
		fitted, left, ok := compact.Fit(items, q.room-q.besides)
		if !ok && q.err != nil {
			return nil, q.failed(q.err)
		} else if !ok {
			return nil, ErrNoRoomToAsk
		}
		left.Pictures += q.left.Pictures
		left.Tokens += q.left.Tokens
		items, q.left = fitted, left
	}
	if q.news = q.left.Any() && q.left != was; q.left.Any() {
		q.size = tokencount.Size{Estimated: (tokencount.Items(items) + q.besides) * q.scale / 100, Window: q.size.Window}
	}
	return items, nil
}

// after has the request start shorter than r, one of the turn's that the server refused,
// which had the same conversation in it.
func (q *squeeze) after(r *rejection) {
	q.refused(r.err, r.long, r.size)
	q.before = q.refusals
}

// tooMuch is how big the last request was that the server found too long, and what it said;
// 0: it found none. It is asked once a shorter one went through: before that, all there is
// is a server that says no.
func (q *squeeze) tooMuch() (int64, model.TooLong) {
	long, is := model.AsTooLong(q.err)
	if !is {
		return 0, long
	}
	return q.last, long
}

// shorter says whether the request, which failed with err, is to be sent again with less
// in it, and has fit see to it: the server found it too long, or there was no room for all
// of the reply.
func (q *squeeze) shorter(err error) bool {
	long, is := model.AsTooLong(err)
	// A reply that came to its end too soon with half of the window free was not short of
	// room: with less to read it would go on as long.
	noRoom := model.CutShort(err) && q.size.Window > 0 && q.size.Total() > q.size.Window/2
	if !is && !noRoom {
		return false
	}
	return q.refused(err, long, q.size.Total())
}

// refused is shorter, for a request of size tokens, as the server counts.
func (q *squeeze) refused(err error, long model.TooLong, size int64) bool {
	q.err, q.last = err, size
	if q.refusals++; q.refusals > len(squeezes) {
		return false
	}
	was := size * 100 / q.scale
	if q.first == 0 {
		q.first = was
	}
	if long.Bytes && !q.bare {
		q.bare = true
		if _, left := compact.WithoutPictures(q.all); left.Pictures > 0 {
			return true // that is what the bytes are
		}
	}
	room := q.first * squeezes[q.refusals-1] / 100
	if long.Limit > 0 { // it says how much it takes
		n := long.Limit - replyRoom(long.Limit)
		if long.Had > 0 {
			n = was * n / long.Had // as tokencount counts
		}
		if n < room || long.Had > 0 && q.refusals == 1 {
			room = n
		}
	}
	q.room = max(room, 1)
	return true
}

// failed is err, the last word on the request, and how often it was made shorter before.
func (q *squeeze) failed(err error) error {
	n := q.refusals - q.before
	if n < 2 {
		return err
	}
	return fmt.Errorf("the request for the summary was sent %d times, shorter each time, and was still too long, the last with about %d tokens. If the model takes that little, say so: model_context_window in config.toml. The server said: %w", n, q.last, err)
}
