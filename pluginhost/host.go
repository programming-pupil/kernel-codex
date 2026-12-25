package pluginhost

import (
	"fmt"
	"sync"
	"time"
)

// Plugin is a program that makes a line, as the user's config names it.
type Plugin struct {
	Name    string
	Command string // an absolute path
	Args    []string
}

// Limits are what a plugin may take.
type Limits struct {
	Start  time.Duration // until it says it is ready
	Answer time.Duration // until it answers
	Grace  time.Duration // for putting its things away, once it is to end
	Memory uint64        // bytes, with all it has started

	// Starts is how often it is started, within Per: a plugin that dies of
	// every question is not to be started for every question.
	Starts int
	Per    time.Duration
}

// DefaultLimits are those of New.
var DefaultLimits = Limits{Start: 5 * time.Second, Answer: time.Second, Grace: 500 * time.Millisecond,
	Memory: 256 << 20, Starts: 3, Per: time.Minute}

// Line is what there is to show of a plugin: the text it came up with, or
// what is wrong with it. After an Err it is started again for the next state.
type Line struct {
	Plugin string
	Text   string
	Err    error
}

// Host keeps the plugins of a session. Each has a goroutine that starts it,
// asks it, and ends it; nobody else does, so whatever happens at the same
// time to a plugin happens there one after the other.
type Host struct {
	limits  Limits
	open    func(Plugin) (*process, error)
	runners []*runner
	keeper  keeper
	closing chan struct{}
	once    sync.Once
	wg      sync.WaitGroup

	showing sync.Mutex
	show    func(Line)

	mu      sync.Mutex
	state   State
	seq     int           // how many states there have been
	settled chan struct{} // closed, and made anew, when a runner is done with one
}

// New is a Host for plugins. show gets each line that is another than the
// plugin's last, one at a time; not after Close. Nothing is started before
// the first Update.
//
// The program calls ServeKeeper first thing in main.
func New(plugins []Plugin, show func(Line)) *Host {
	return newHost(plugins, DefaultLimits, nil, show)
}

// newHost has the plugins start in processes, unless a test has its own way.
func newHost(plugins []Plugin, l Limits, start func(Plugin) (*process, error), show func(Line)) *Host {
	h := &Host{limits: l, open: start, show: show, closing: make(chan struct{}), settled: make(chan struct{})}
	if h.open == nil {
		h.open = func(p Plugin) (*process, error) { return open(p, l.Grace, &h.keeper) }
	}
	for _, p := range plugins {
		r := &runner{Host: h, plugin: p, wake: make(chan struct{}, 1)}
		h.runners = append(h.runners, r)
		h.wg.Go(r.run)
	}
	return h
}

// Update has every plugin asked about s. It never waits. A plugin still busy
// with the last state is asked when it is done, about the newest one then:
// nobody wants a line of a state that is over.
func (h *Host) Update(s State) {
	h.mu.Lock()
	h.state = s
	h.seq++
	h.mu.Unlock()
	for _, r := range h.runners {
		select {
		case r.wake <- struct{}{}:
		default: // it will look anyway
		}
	}
}

// Settle waits until every plugin is done with the last state, and most at
// most. It returns the names of those that are not.
func (h *Host) Settle(most time.Duration) []string {
	timer := time.NewTimer(most)
	defer timer.Stop()
	for {
		h.mu.Lock()
		var busy []string
		for _, r := range h.runners {
			if r.done < h.seq {
				busy = append(busy, r.plugin.Name)
			}
		}
		settled := h.settled
		h.mu.Unlock()
		if busy == nil {
			return nil
		}
		select {
		case <-settled:
		case <-timer.C:
			return busy
		case <-h.closing:
			return nil
		}
	}
}

// Close ends the plugins, with all they started, and returns when they are
// gone.
func (h *Host) Close() {
	h.once.Do(func() { close(h.closing) })
	h.wg.Wait()
	h.keeper.close()
}

func (h *Host) say(l Line) {
	select {
	case <-h.closing: // whatever became of it, it was told to end
		return
	default:
	}
	h.showing.Lock()
	defer h.showing.Unlock()
	h.show(l)
}

// newest is the last state there was, and which it is.
func (h *Host) newest() (State, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state, h.seq
}

// settle says that r is done with the state seq.
func (h *Host) settle(r *runner, seq int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r.done = seq
	close(h.settled)
	h.settled = make(chan struct{})
}

// errLate, errSlow, errTooMuch say what a plugin was ended for.
type errLate struct{ after time.Duration }

func (e errLate) Error() string {
	return fmt.Sprintf("it did not answer within %v, and was ended", e.after)
}

type errSlow struct{ after time.Duration }

func (e errSlow) Error() string {
	return fmt.Sprintf("it did not say that it is ready within %v, and was ended (does it flush what it writes?)", e.after)
}

type errTooMuch struct{ most uint64 }

func (e errTooMuch) Error() string {
	return fmt.Sprintf("it took more than %d MB of memory, with what it had started, and was ended", e.most>>20)
}
