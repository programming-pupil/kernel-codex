package codemode

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// run is a script under way, as whoever started it knows it: what it has
// shown and stored, and the calls it has made, which run here. The engine is
// elsewhere: in a goroutine of its own, or, since Lesson 74, in a process of
// its own. To the script, run is the world.
type run struct {
	ctx    context.Context
	tools  []Tool
	limits Limits
	kept   *Store            // Lesson 73, as the next
	tell   func(text string) // Script.Notify

	reply func(id int, r Reply) // gives the engine the reply of a call
	halt  func(reason error)    // has the engine stop, as soon as it can

	stuck chan struct{} // closed when the script was told to stop, and has not
	why   error         // what it was told; set before stuck is closed

	yield   chan bool      // has something in it when the script asks to be looked at: true, for it said something
	running sync.WaitGroup // the calls that have no reply yet

	mu      sync.Mutex // guards what is below: others may look, and go on without the script
	out     Outcome    // what is known of it at the end: Err, Unseen
	shown   shown      // since it was last taken
	stored  []Stored   // since it was last taken
	missed  []string   // keys it looked for, and found nothing
	looked  bool       // somebody waits for it, or is about to, and will Take
	notices int        // how often it said notify()
	quiet   int        // of those, how many were too many, since it was last taken
	calls   []*call
	closed  bool // the script is over, or left behind: no more calls, nothing more shown
	final   bool // so are its calls: out is what came of it
}

// stop ends the script from outside, for reason.
func (r *run) stop(reason error) {
	r.halt(reason)
	r.why = reason
	time.AfterFunc(grace, func() { close(r.stuck) })
}

// outcome waits for the script to be over, or to have to be left behind,
// and says why it did not get to its end.
func (r *run) outcome(done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-r.ctx.Done():
		select {
		case err := <-done: // it was over, just then
			return err
		default:
			err := context.Cause(r.ctx)
			r.halt(err)
			return err
		}
	case <-r.stuck:
		return r.why
	}
}

// end closes the outcome: what the script still does is not in it. It
// waits for the calls.
func (r *run) end(err error) {
	r.mu.Lock()
	r.closed, r.out.Err = true, err
	r.mu.Unlock()
	r.running.Wait() // none is added once closed is set
	r.mu.Lock()
	r.final = true
	r.mu.Unlock()
}

// show adds text to what the script shows.
func (r *run) show(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.shown.text(text)
	}
}

// more is the rest of a text that came in pieces.
func (r *run) more(text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.shown.more(text)
	}
}

func (r *run) picture(dataURL string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.shown.picture(dataURL)
	}
}

func (r *run) unseen(errs []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.out.Unseen = errs
	}
}

// docs is what ALL_TOOLS is, as JSON: the prelude asks once, the first time
// the script says ALL_TOOLS. Most never do, and need not wait for it.
func (r *run) docs() string {
	type doc struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	docs := []doc{}
	for _, t := range r.tools {
		if t.Doc != nil {
			docs = append(docs, doc{t.Name, t.Doc()})
		}
	}
	b, _ := json.Marshal(docs) // two strings each
	return string(b)
}

// call is a call as the run keeps it.
type call struct {
	tool   *Tool
	reply  Reply
	failed bool
	done   bool // there is a reply
	seen   bool // the script has the reply, and here it is dropped
}

// called is c now; over says that the script is.
func (c *call) called(over bool) Called {
	return Called{Name: c.tool.Name, Failed: c.failed, Late: over && !c.seen, Running: !c.done, Text: c.reply.Text}
}

// call starts the call id, the next one.
func (r *run) call(_, tool int, input string) {
	if start := r.enter(tool, input); start != nil {
		start()
	}
}

// enter puts a call in the books, and returns what starts it: from here on
// it will run to its end. nil: the script is over, and calls nothing.
func (r *run) enter(tool int, input string) (start func()) {
	c := &call{tool: &r.tools[tool]}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	id := len(r.calls)
	r.calls = append(r.calls, c)
	r.running.Add(1)
	return func() {
		var wait func() Reply
		defer func() {
			if wait == nil { // Call panicked: no reply will come, and Run is not to wait for one
				r.running.Done()
			}
		}()
		wait = c.tool.Call(r.ctx, input)
		go func() {
			defer r.running.Done()
			reply := wait()
			if n := len(reply.Data) + len(reply.Text); n > maxPayload {
				reply = Reply{Failed: true, Text: fmt.Sprintf("the result is %s, more than %s: ask for less of it", size(n), size(maxPayload))}
			}
			r.mu.Lock()
			c.reply, c.failed, c.done = reply, reply.Failed, true
			r.mu.Unlock()
			r.reply(id, reply)
		}()
	}
}

// got says that the script has the reply of the call id, unless it is over:
// then it does not get it.
func (r *run) got(id int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	c := r.calls[id]
	if c.seen = true; !c.failed {
		c.reply = Reply{} // it may be large, and nobody asks for it again
	}
	return true
}
