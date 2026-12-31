package shorten

import (
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

const (
	// Recent is how many of the model's last replies keep whole what their calls returned:
	// what it is at work with. From 1 to 8, the bill is nearly the same.
	Recent = 3
	// Least is how many tokens it has to spare to shorten one result: less is not worth a
	// file, nor a second look.
	Least = 200
	// MostPictures is how many bytes of old pictures may be in a request. In tokens they are
	// next to nothing, and cost no more: but a request has a size, too. In Codex's issue
	// 41338 one of 34 MB came back as a bad request, and nearly all of it was pictures.
	MostPictures = 8 << 20
)

// Why is why old results are shortened now.
type Why string

// The reasons there are.
const (
	// Paid: what it has cost to send them along is as much as it costs to have what comes
	// after them read anew.
	Paid Why = "paid"
	// Cold: the server has nothing of the conversation any more, or not for this model. All
	// of it is read anew in any case.
	Cold Why = "cold"
	// Full: the conversation is too long, and this makes enough room. A summary would, too,
	// but costs a request, and what it does not say is gone.
	Full Why = "full"
	// Heavy: the pictures are too many bytes.
	Heavy Why = "heavy"
)

// Old is a result that may go.
type Old struct {
	// At is where it is among the items.
	At int
	// Spares is about how many tokens each request has less without it, and Bytes how many
	// bytes of pictures.
	Spares, Bytes int64
	// Carried is how many requests have had it since it was old.
	Carried int
}

// Plan is what there is to shorten in a conversation, and what speaks for it.
type Plan struct {
	Old []Old // the oldest first
	// Spares and Bytes are those of all of Old.
	Spares, Bytes int64
	// Carried is what it has cost to have them in the requests since they were old, and
	// Anew what it would cost, more than now, to have the conversation read anew from where
	// the server does not know it any more (promptcache.Reached): both in tokens of the
	// input at their full price. In a long one that is well before the first of them: most of
	// what is read anew is short already.
	Carried, Anew float64
}

// Look looks at items, a conversation. short is what would stay of the i-th of them, and
// how many bytes of pictures go; false: it stays as it is. r is what the server takes for
// what it has in its cache: that is all up to the end of the last reply. What came after is
// new to it in any case.
func Look(items []codexapi.Item, r promptcache.Rates, short func(i int) (it codexapi.Item, bytes int64, ok bool)) Plan {
	var p Plan
	since := make([]int, len(items)) // how many replies came after each
	sent := 0
	for i, n, in := len(items)-1, 0, false; i >= 0; i-- {
		// Of the items of one reply, the last one is met first: that is where one more has
		// come after all that is before them. What the server puts among them, a search of
		// its own, is part of it.
		switch it := items[i]; {
		case it.FromModel():
			if !in {
				n, in = n+1, true
			}
			sent = max(sent, i+1)
		case it.IsToolOutput(), it.IsContextOutput(), it.Role != "":
			in = false
		}
		since[i] = n
	}
	size := make([]int64, len(items)) // of each, as it would be
	for i, it := range items {
		size[i] = tokencount.Item(it)
		if it.IsToolOutput() && since[i] >= Recent {
			if s, bytes, ok := short(i); ok {
				m := tokencount.Item(s)
				if spares := size[i] - m; spares >= Least || bytes > 0 {
					o := Old{At: i, Spares: spares, Bytes: bytes, Carried: since[i] - Recent}
					p.Old = append(p.Old, o)
					p.Spares, p.Bytes = p.Spares+spares, p.Bytes+bytes
					p.Carried += r.Read * float64(spares) * float64(o.Carried)
					size[i] = m
				}
			}
		}
	}
	if len(p.Old) > 0 {
		for i := promptcache.Reached(items, p.Old[0].At); i < sent; i++ {
			p.Anew += (r.Write - r.Read) * float64(size[i])
		}
	}
	return p
}

// Now says whether it is time, and why. cold: the server has nothing of the conversation.
// over is how many tokens the conversation has to lose to be short enough; 0: it is.
//
// Nobody knows how many requests are still to come, and with that, whether it pays. But it is
// the question of whether to rent or to buy. Whoever rents until what they have paid is what
// it costs to buy, and then buys, has paid about twice the least there was to pay, at the
// worst, whatever comes. So what the old results have cost so far is held against what it costs to
// be rid of them. It takes no number that somebody would have to choose, and holds for a
// model whose cache costs a twentieth as well: it waits longer there. And it cannot go on
// and on: what is short has cost nothing yet.
func (p Plan) Now(cold bool, over int64) (Why, bool) {
	switch {
	case len(p.Old) == 0:
	case over > 0:
		// If this is not enough, a summary comes next. It is the better the more there is to
		// write it from, and the server has all of that as it is.
		if p.Spares >= over {
			return Full, true
		}
	case cold:
		return Cold, true
	case p.Bytes >= MostPictures:
		return Heavy, true
	case p.Carried > 0 && p.Carried >= p.Anew:
		return Paid, true
	}
	return "", false
}

// Gone says whether the server may have dropped what it read at last, asked to keep it for
// ttl (promptcache.TTL30m, or ""; TTL12h). It keeps it for so long at least, and does not say
// for how long it did.
func Gone(last, now time.Time, ttl string) bool {
	d := 30 * time.Minute
	if ttl == promptcache.TTL12h {
		d = 12 * time.Hour
	}
	// By the clock on the wall: the other one stands still while the machine sleeps, and a
	// night would be no time at all.
	return !last.IsZero() && now.Round(0).Sub(last.Round(0)) >= d
}
