package codemode

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/dop251/goja"
)

// Tool is a tool as a script has it: tools.Name(input).
type Tool struct {
	Name string
	// Text says it takes a string, which Call gets as it is. Else it takes
	// an object, which Call gets as JSON, "{}" if the script gave nothing.
	Text bool
	// Call starts a call, and returns what waits for its reply. The script
	// stands still until Call returns, so calls start in the order the
	// script made them; it goes on while they run, side by side as far as
	// Call allows. Once ctx ends, wait must return soon.
	Call func(ctx context.Context, input string) (wait func() Reply)
	// Doc is what there is to read of the tool, for a script that looks
	// through ALL_TOOLS. It is asked when one does. Lesson 71.
	Doc func() string
}

// Reply is what came of a call.
type Reply struct {
	// Data is the result as JSON, and the script gets its value; nil: the
	// script gets Text, a string.
	Data json.RawMessage
	Text string
	// Failed says that the call failed, and Text why: the script gets an
	// Error, thrown where it awaits the call.
	Failed bool
}

// Called is a call a script made.
type Called struct {
	Name   string
	Failed bool
	// Late says the script was over before the call was: it never got
	// what the tool said.
	Late bool
	// Running says there is no reply yet: the script is not over either.
	// Lesson 72.
	Running bool
	// Text is what the tool said, of a call that failed or was late.
	Text string
}

// call is a call as the run keeps it.
type call struct {
	tool   *Tool
	reply  Reply
	failed bool
	done   bool // there is a reply
	seen   bool // the script has the reply, and here it is dropped
	at     string
	settle func(value any, failed bool) error // the script's goroutine only
}

// called is c now; over says that the script is.
func (c *call) called(over bool) Called {
	return Called{Name: c.tool.Name, Failed: c.failed, Late: over && !c.seen, Running: !c.done, Text: c.reply.Text}
}

// call is what tools.name(input) comes to, i being the tool: it starts the
// call, and gives the script the promise of its result.
func (r *run) call(fc goja.FunctionCall) goja.Value {
	c := &call{tool: &r.tools[fc.Argument(0).ToInteger()], at: r.here()}
	p, resolve, reject := r.vm.NewPromise()
	c.settle = func(v any, failed bool) error {
		if failed {
			return reject(v)
		}
		return resolve(v)
	}
	if !r.add(c) {
		_ = reject(r.error(fmt.Sprintf("a script makes %d calls at most: do the rest in another", r.limits.Calls), c.at))
		return r.vm.ToValue(p)
	}
	// Whoever runs the call may let the script wait for its turn: that is
	// no time it computes.
	r.watch.off()
	var wait func() Reply
	func() {
		defer func() {
			r.watch.on()
			if wait == nil { // Call panicked: no reply will come, and Run is not to wait for one
				r.running.Done()
			}
		}()
		wait = c.tool.Call(r.ctx, fc.Argument(1).String())
	}()
	go func() {
		defer r.running.Done()
		r.arrive(arrival{call: c, reply: wait()})
	}()
	return r.vm.ToValue(p)
}

// arrival is something the script waits for: reply, the reply of call, or
// that the time of timer has come. call or timer is set.
type arrival struct {
	call  *call
	reply Reply
	timer *timer
}

// arrive puts a in the script's way. A call is waited for till then, not a
// moment less: a script that finds nothing there, and nothing to wait for,
// gives up (next).
func (r *run) arrive(a arrival) {
	r.mu.Lock()
	if c := a.call; c != nil {
		c.reply, c.failed, c.done = a.reply, a.reply.Failed, true
		r.waiting--
	}
	r.came = append(r.came, arrival{call: a.call, timer: a.timer}) // the reply is the call's now
	r.mu.Unlock()
	select {
	case r.arrived <- struct{}{}:
	default: // it has been told, and will find them all
	}
}

// add puts c among the calls; false: there are as many as there may be, or
// the script is over.
func (r *run) add(c *call) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(r.calls) >= r.limits.Calls {
		return false
	}
	r.calls = append(r.calls, c)
	r.waiting++
	r.running.Add(1)
	return true
}

// next waits for something to arrive, and gives it to the script, which
// goes on till it waits again. An error is the engine's, or that nothing can
// come.
func (r *run) next() error {
	for {
		r.mu.Lock()
		if r.closed { // left behind: the replies are not for it any more
			r.mu.Unlock()
			return context.Canceled
		}
		// A call that ctx stopped has failed, but the script is not to
		// hear of it: it would catch the error, and go on.
		if r.ctx.Err() != nil {
			r.mu.Unlock()
			return context.Cause(r.ctx)
		}
		if len(r.came) > 0 {
			a := r.came[0]
			r.came = r.came[1:]
			if t := a.timer; t != nil {
				r.mu.Unlock()
				return r.engine(func() error { return r.fire(t) })
			}
			c := a.call
			reply := c.reply
			if c.seen = true; !c.failed {
				c.reply = Reply{} // it may be large, and nobody asks for it again
			}
			r.mu.Unlock()
			return r.engine(func() error { return r.give(c, reply) })
		}
		waiting := r.waiting
		r.mu.Unlock()
		if waiting == 0 && len(r.timers) == 0 {
			return errNobodySettles
		}
		select {
		case <-r.arrived:
		case <-r.ctx.Done():
			return context.Cause(r.ctx)
		}
	}
}

// give settles c's promise. What waits for it runs, before give returns.
func (r *run) give(c *call, reply Reply) error {
	if reply.Failed {
		return c.settle(r.error(c.tool.Name+": "+reply.Text, c.at), true)
	}
	if reply.Data != nil {
		if v, err := r.parse(goja.Undefined(), r.vm.ToValue(string(reply.Data))); err == nil {
			return c.settle(v, false)
		}
	}
	return c.settle(reply.Text, false)
}

// error is an Error of the script's, made where at says.
func (r *run) error(message, at string) goja.Value {
	e, err := r.failure(goja.Undefined(), r.vm.ToValue(message), r.vm.ToValue(at))
	if err != nil {
		return r.vm.ToValue(message)
	}
	return e
}

// here is the place in the script that is running, written as goja writes
// the stack of an error (frame).
func (r *run) here() string {
	var b strings.Builder
	for _, f := range r.vm.CaptureCallStack(0, nil) {
		if f.SrcName() == source {
			p := f.Position()
			fmt.Fprintf(&b, "\tat %s:%d:%d(0)\n", source, p.Line, p.Column)
		}
	}
	return b.String()
}

// track keeps the promises that were rejected while nobody looked. Many
// are looked at a moment later: the script starts two calls, and awaits
// one after the other.
func (r *run) track(p *goja.Promise, op goja.PromiseRejectionOperation) {
	if op == goja.PromiseRejectionReject {
		r.unseen = append(r.unseen, p)
	} else {
		r.unseen = slices.DeleteFunc(r.unseen, func(q *goja.Promise) bool { return p == q })
	}
}

// lookBack puts into the outcome what the script did not look at. main is
// its own promise, which settled looks at.
func (r *run) lookBack(main *goja.Promise) {
	var said []string
	for _, p := range r.unseen {
		if p != main {
			said = append(said, r.thrown(p.Result()).Error())
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.out.Unseen = said
	}
}
