package engine

import (
	"context"
	"sync"
)

// Lesson 72: a script may go on after the call that started it is over, and
// after the request, and the turn. Its calls then run beside the model's
// own: the model patches a file while the script has the tests run on it. So
// which calls may run at the same time is not a question of one reply any
// more, nor of one script, but of the session.

// Floor is where the calls of a session run, the model's and those that its
// scripts make. One that may run beside others (Config.Parallel) does; one
// that runs alone has the floor to itself, whoever made it. A session has
// one, and gives it to each of its turns (Config.Floor).
//
// The model comes first: while a call of its waits for the floor, no
// script's starts. So it waits for the calls that run, NestedAtOnce of a
// script's at most, not for the three hundred behind them.
//
// A script's call starts only while a turn runs. Between turns nobody sees
// what it does, and nobody could be asked; it waits for the next turn. One
// that runs already runs on.
//
// In Codex the calls of scripts wait for a turn as well, but not for the
// model's calls, nor the model's for them: each has a lock of its own
// (ToolCallRuntime::new, core/src/tools/parallel.rs). It is a read-write
// lock that serves whoever came first (tokio's RwLock); Go's makes no such
// promise, nor do goroutines reach a lock in the order they were started.
type Floor struct {
	mu      sync.Mutex // also held while Notify hears of something: it hears one thing at a time, in order
	turns   int        // running
	model   []*place   // the model's calls that wait, the oldest first
	scripts []*place   // the scripts'
	running int
	nested  int // of those running, how many are a script's
	alone   bool
}

// NewFloor returns a Floor nothing runs on.
func NewFloor() *Floor { return &Floor{} }

// place is what a call has on the floor. The floor's mu guards it.
type place struct {
	nested, parallel bool
	ctx              context.Context // once it has ended, there is no use in starting; nil: it never does
	start            func()          // called with mu held, once the call may run
	never            func()          // or this, if ctx ended first
	state            int             // waiting, onFloor, gone
}

const (
	waiting = iota
	onFloor
	gone
)

// turn says that a turn begins, and over that it is over.
func (f *Floor) turn() (over func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turns++
	f.admit()
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.turns--
	}
}

// enter puts p in line, and starts who may start.
func (f *Floor) enter(p *place) {
	if p.nested {
		f.scripts = append(f.scripts, p)
	} else {
		f.model = append(f.model, p)
	}
	f.admit()
}

// admit starts the calls that may start now, in the order they came.
func (f *Floor) admit() {
	for len(f.model) > 0 && f.fits(f.model[0]) {
		p := f.model[0]
		f.model = f.model[1:]
		f.let(p)
	}
	for len(f.scripts) > 0 {
		p := f.scripts[0]
		if p.state == waiting && p.ctx.Err() == nil {
			if len(f.model) > 0 || f.turns == 0 || f.nested >= NestedAtOnce || !f.fits(p) {
				return
			}
			f.scripts = f.scripts[1:]
			f.let(p)
			continue
		}
		f.scripts = f.scripts[1:]
		f.giveUp(p)
	}
}

func (f *Floor) fits(p *place) bool { return !f.alone && (p.parallel || f.running == 0) }

func (f *Floor) let(p *place) {
	p.state = onFloor
	f.running++
	f.alone = !p.parallel
	if p.nested {
		f.nested++
	}
	p.start()
}

// giveUp tells a call that it will never run, if it still waited.
func (f *Floor) giveUp(p *place) {
	if p.state == waiting {
		p.state = gone
		if p.never != nil {
			p.never()
		}
	}
}

// leave takes p off the floor, or out of the line. Twice is as good as once.
func (f *Floor) leave(p *place) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.leaves(p)
	f.admit()
}

func (f *Floor) leaves(p *place) {
	switch p.state {
	case waiting:
		for _, line := range []*[]*place{&f.model, &f.scripts} {
			for i, q := range *line {
				if q == p {
					*line = append((*line)[:i:i], (*line)[i+1:]...)
					break
				}
			}
		}
		f.giveUp(p)
	case onFloor:
		f.running--
		if !p.parallel {
			f.alone = false
		}
		if p.nested {
			f.nested--
		}
	}
	p.state = gone
}

// notify is Config.Notify, which hears one thing at a time: a script's
// calls start and end while the turn does something else.
func (cfg Config) notify(ev Event) {
	if cfg.Notify != nil {
		cfg.Floor.mu.Lock()
		defer cfg.Floor.mu.Unlock()
		cfg.Notify(ev)
	}
}

// start has c run once there is room for it on the floor. A call that makes
// calls, or waits for those of a script, needs none: the calls do.
func (r *round) start(c *call) bool {
	if makes := r.cfg.MakesCalls; makes != nil && makes(c.item.QualifiedName()) {
		r.begin(c)
		return true
	}
	f := r.cfg.Floor
	now, entered := true, false
	c.place = &place{parallel: c.parallel, start: func() {
		if now {
			entered = true
			return
		}
		go func() { // the turn's goroutine starts it, as it does all
			select {
			case r.entered <- c:
			case <-r.stop:
			}
		}()
	}}
	f.mu.Lock()
	f.enter(c.place)
	now = false
	f.mu.Unlock()
	if entered {
		r.begin(c)
	}
	return true
}

// begin runs c, or asks whether it may (Lesson 110).
func (r *round) begin(c *call) {
	ctx := context.WithValue(r.ctx, callerKey{}, &caller{r, c})
	if ask := r.mayRun(ctx, c); ask != nil {
		c.asking = true
		go r.ask(ctx, c, ask)
		return
	}
	r.run1(c)
}

// vacate has the round's calls off the floor: those left behind too, which
// may still be running. Nobody waits for them any more.
func (r *round) vacate() {
	for _, c := range r.calls {
		if c.place != nil {
			r.cfg.Floor.leave(c.place)
		}
	}
}
