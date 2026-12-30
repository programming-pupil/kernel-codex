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
	watchers map[int]func(Notice)
	last     int
}

// NewKeeper is a Keeper that has heard nothing yet.
func NewKeeper() *Keeper { return &Keeper{watchers: map[int]func(Notice){}} }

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
	for _, g := range gs {
		for _, n := range k.board.Take(g, h.Got) {
			for _, tell := range k.watchers {
				tell(n)
			}
		}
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

// Groups is all that is known now.
func (k *Keeper) Groups() []Group {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.board.Groups) // what they point to is never changed, only replaced
}
