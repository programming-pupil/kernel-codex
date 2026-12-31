package quota

import (
	"slices"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Keeper keeps the limits of one account: whoever sends requests with its key
// has all that the server says go through Heard (codexapi.Client.Heard), and
// whoever wants to know asks Groups, or is told (Watch).
//
// It is made for a provider and a key, not for a session: two sessions with
// one key share what there is, and so do the searches and the pictures. Another
// provider is another account, and gets another Keeper: what was known of the
// one is never said of the other.
type Keeper struct {
	mu       sync.Mutex
	board    Board
	skew     time.Duration // the last reply's: an event has no Date
	file     *file         // nil: kept in memory only
	watchers map[int]func(Notice)
	last     int
}

// NewKeeper is a Keeper that has heard nothing yet, and forgets all of it with
// the process.
func NewKeeper() *Keeper { return &Keeper{watchers: map[int]func(Notice){}} }

// Open is the Keeper of account, a digest that says which one, kept in the
// file at path with the others: it knows what other processes heard, and they
// know what it hears.
func Open(path, account string) *Keeper {
	k := NewKeeper()
	k.file = &file{path: path, account: account}
	return k
}

// Heard takes in what a server said, if it is about limits.
func (k *Keeper) Heard(h codexapi.Heard) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if skew, ok := Skew(h.Header, h.Got); ok {
		k.skew = skew
	}
	s := Span{h.Asked, h.Got}
	gs := Headers(h.Header, h.Model, s, k.skew)
	if g, ok := Event(h.Event, s, k.skew); ok {
		gs = append(gs, g)
	}
	if len(gs) == 0 {
		return // most replies: nothing to write
	}
	var news []Notice
	took := false
	take := func(b Board) Board {
		// It is later by now than when the reply came: it waited for the file, and the
		// computer may have slept meanwhile. What others heard since is no time to come.
		now := time.Now()
		if h.Got.After(now) {
			now = h.Got
		}
		k.join(b, now)
		for _, g := range gs {
			news = append(news, k.board.Take(g, now)...)
		}
		took = true
		return k.board
	}
	if k.file != nil {
		_ = k.file.update(take, h.Got)
	}
	if !took {
		// Without the file, in memory: a home that is full, or read only, is
		// no reason for a turn to fail, nor to bother anybody.
		take(Board{})
	}
	for _, n := range news {
		for _, tell := range k.watchers {
			tell(n)
		}
	}
}

// join adds what the file has, other processes' doing, to what is known here.
func (k *Keeper) join(b Board, now time.Time) {
	for _, g := range b.Groups {
		k.board.Take(g, now)
	}
}

// Watch has tell called with each Notice from now on, one at a time, until
// stop is called; once that has returned, tell is not called any more. It must
// return soon, and not call the Keeper: the request whose reply brought the
// news waits for it.
func (k *Keeper) Watch(tell func(Notice)) (stop func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.last++
	id := k.last
	k.watchers[id] = tell
	return func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		delete(k.watchers, id)
	}
}

// Groups is all that is known now, by this process and the others.
func (k *Keeper) Groups() []Group {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.file != nil {
		if all, err := k.file.read(); err == nil {
			k.join(all[k.file.account], time.Now())
		}
	}
	return slices.Clone(k.board.Groups) // what they point to is never changed, only replaced
}
