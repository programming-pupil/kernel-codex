package pluginhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/lines"
)

// runner has one plugin in its care. All its fields but done are run's own.
type runner struct {
	*Host
	plugin Plugin
	wake   chan struct{} // there is a new state
	done   int           // the last state it is done with; under Host.mu

	c      *conversation // nil: it does not run
	starts []time.Time   // the last ones
	off    bool          // it has been said that it is not started any more
	shown  string
}

// process is a plugin that runs, as far as a runner is concerned. In a test
// it is two pipes and a goroutine.
type process struct {
	in     io.WriteCloser
	out    io.Reader
	exited <-chan struct{} // closed when the plugin has ended by itself
	memory func() uint64   // what it takes, with all it has started

	// stop ends it, with all it has started, and gives it so long to do that
	// by itself first. What it has said can still be read after. reap comes
	// after stop, and says how it ended, and the last it wrote on stderr.
	stop func(wait time.Duration)
	reap func() (how, last string)
}

// conversation is a process, and what is going on with it.
type conversation struct {
	*process
	heard chan heard    // what it says, a message at a time
	over  chan struct{} // closed: it takes too much memory
	quit  chan struct{} // closed: nobody listens any more
	id    int           // of the last question
	ended bool          // it has been stopped
}

type heard struct {
	message
	err error
}

var (
	errClosed = errors.New("closed")
	errEnded  = errors.New("it ended") // by itself
	errOften  = errors.New("not started again for now")
)

func (r *runner) run() {
	defer func() {
		if r.c != nil {
			r.drop(r.limits.Grace)
		}
	}()
	for {
		if err := r.idle(); errors.Is(err, errClosed) {
			return
		} else if err != nil {
			r.fail(err)
			continue
		}
		s, seq := r.newest()
		text, err := r.ask(s)
		switch {
		case errors.Is(err, errClosed):
			return
		case err != nil:
			r.fail(err)
		case text != r.shown:
			r.shown = text
			if text != "" {
				r.say(Line{Plugin: r.plugin.Name, Text: text})
			}
		}
		r.settle(r, seq)
	}
}

// idle waits until there is a state to ask about. An error is what has become
// of the plugin meanwhile. That comes first, if both are there: a question to
// a plugin that is gone would only fail.
func (r *runner) idle() error {
	c := r.c
	if c == nil {
		c = &conversation{process: &process{}} // its channels are nil: nothing ever comes
	}
	for {
		select {
		case <-r.closing:
			return errClosed
		case h := <-c.heard:
			return unasked(h)
		case <-c.exited:
			return errEnded
		case <-c.over:
			return errTooMuch{r.limits.Memory}
		default:
			if _, seq := r.newest(); seq > r.done {
				return nil
			}
		}
		select {
		case <-r.wake: // look again
		case <-r.closing:
			return errClosed
		case h := <-c.heard:
			return unasked(h)
		case <-c.exited:
			return errEnded
		case <-c.over:
			return errTooMuch{r.limits.Memory}
		}
	}
}

// unasked is what is wrong with h, said by a plugin that nobody had asked.
func unasked(h heard) error {
	if h.err != nil {
		return h.err
	}
	return errNonsense{fmt.Sprintf("a %q, and nobody had asked", lines.Short(h.Type, 60))}
}

// ask has the plugin make a line of s. It is started if it does not run.
func (r *runner) ask(s State) (string, error) {
	if r.c == nil {
		if err := r.start(); err != nil {
			return "", err
		}
	}
	r.c.id++
	r.c.tell(message{Type: msgAsk, ID: r.c.id, State: &s})
	m, err := r.hear(r.limits.Answer, errLate{r.limits.Answer})
	switch {
	case err != nil:
		return "", err
	case m.Type != msgLine:
		return "", errNonsense{fmt.Sprintf("a %q, and was asked for a %q", lines.Short(m.Type, 60), msgLine)}
	case m.ID != r.c.id:
		return "", errNonsense{fmt.Sprintf("the answer to question %d, and was asked question %d", m.ID, r.c.id)}
	}
	return clean(m.Text), nil
}

// start starts the plugin, and waits until it is ready.
func (r *runner) start() error {
	now := time.Now()
	for len(r.starts) > 0 && now.Sub(r.starts[0]) >= r.limits.Per {
		r.starts = r.starts[1:]
	}
	if len(r.starts) >= r.limits.Starts {
		return errOften
	}
	r.starts, r.off = append(r.starts, now), false
	p, err := r.open(r.plugin)
	if err != nil {
		return fmt.Errorf("it cannot be started: %w", err)
	}
	r.c = r.converse(p)
	m, err := r.hear(r.limits.Start, errSlow{r.limits.Start})
	switch {
	case err != nil:
		return err
	case m.Type != msgReady:
		return errNonsense{fmt.Sprintf("a %q first, and that is to be a %q", lines.Short(m.Type, 60), msgReady)}
	case m.Protocol != protocol:
		return fmt.Errorf("it speaks version %d, and this is version %d", m.Protocol, protocol)
	}
	return nil
}

func (r *runner) converse(p *process) *conversation {
	c := &conversation{process: p, heard: make(chan heard), over: make(chan struct{}), quit: make(chan struct{})}
	go c.listen()
	go c.watch(r.limits.Memory)
	return c
}

// listen reads what the plugin says, no faster than it is heard: a plugin
// that never stops talking fills a pipe, and waits.
func (c *conversation) listen() {
	in := lines.NewReader(c.out, maxLine)
	for {
		m, err := next(in)
		select {
		case c.heard <- heard{m, err}:
		case <-c.quit:
			return
		}
		if err != nil {
			return
		}
	}
}

// How often watch looks: tick, and less often as long as nothing changes.
const (
	tick     = 50 * time.Millisecond
	slowTick = 500 * time.Millisecond
)

// watch looks how much memory the plugin takes.
func (c *conversation) watch(most uint64) {
	last, pause := uint64(0), tick
	for {
		select {
		case <-c.quit:
			return
		case <-time.After(pause):
		}
		now := c.memory()
		if now > most {
			close(c.over)
			return
		}
		if now != last {
			pause = tick
		} else {
			pause = min(2*pause, slowTick)
		}
		last = now
	}
}

// tell sends m. It does not wait: a plugin that does not read would hold it
// up once the pipe is full. The write ends when the plugin does, at the
// latest; that it failed says no more than that the plugin is gone, and that
// is heard anyway.
func (c *conversation) tell(m message) {
	b, _ := json.Marshal(m)
	go func() { _, _ = c.in.Write(append(b, '\n')) }()
}

// drain is how long is waited for the end of a pipe, once all that is known to
// write to it is gone.
const drain = time.Second

// hear waits for what the plugin says next, and most at most. What it is
// doing and what is to be done with it can come at the same moment, and then
// it is here, and only here, that one of them is first: what it has said
// counts, if it has said it by the time somebody looks.
func (r *runner) hear(most time.Duration, late error) (message, error) {
	timer := time.NewTimer(most)
	defer timer.Stop()
	c := r.c
	var why error
	select {
	case h := <-c.heard:
		return h.message, h.err
	case <-c.exited:
		// Its answer may lie in the pipe. It ends where the last of those
		// that can write to it do: they go first.
		c.end(0)
		select {
		case h := <-c.heard:
			if errors.Is(h.err, io.EOF) {
				return h.message, errEnded
			}
			return h.message, h.err
		case <-time.After(drain): // somebody got away, and holds the pipe
			return message{}, errEnded
		}
	case <-timer.C:
		why = late
	case <-c.over:
		why = errTooMuch{r.limits.Memory}
	case <-r.closing:
		return message{}, errClosed
	}
	select {
	case h := <-c.heard:
		return h.message, h.err
	default:
		return message{}, why
	}
}

// fail ends the plugin, if it runs, and says why.
func (r *runner) fail(err error) {
	if errors.Is(err, errOften) {
		if r.off {
			return
		}
		r.off = true
		err = fmt.Errorf("%w: it was started %d times within %v", err, r.limits.Starts, r.limits.Per)
	}
	if r.c != nil {
		wait := time.Duration(0)
		if errors.Is(err, io.EOF) { // its stdout has ended: so has it, or it is about to
			wait, err = r.limits.Grace, errEnded
		}
		how, last := r.drop(wait)
		if errors.Is(err, errEnded) {
			err = fmt.Errorf("%w: %s", err, how)
		}
		if last = clean(last); last != "" {
			err = fmt.Errorf("%w. The last on its stderr: %s", err, last)
		}
	}
	r.shown = "" // what comes next is news
	r.say(Line{Plugin: r.plugin.Name, Err: err})
}

// drop ends the plugin, and forgets it.
func (r *runner) drop(wait time.Duration) (how, last string) {
	c := r.c
	r.c = nil
	c.end(wait)
	close(c.quit)
	return c.reap()
}

func (c *conversation) end(wait time.Duration) {
	if !c.ended {
		c.ended = true
		c.stop(wait)
	}
}
