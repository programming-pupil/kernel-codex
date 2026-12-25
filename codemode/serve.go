package codemode

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// Lesson 74: the process a script runs in, its end of the pipe.

const (
	// alive is how often a script's process says that it is there, whatever
	// the script does; silence is how long kcodex waits for a word of it, or
	// for it to take one, before it is given up.
	alive   = 5 * time.Second
	silence = 15 * time.Second
	// maxStack is how large a stack may get in a script's process. Go ends
	// one where it gets larger, as it ends one at 1 GB otherwise.
	maxStack = 32 << 20
)

// Serve runs one script for the kcodex at the other end of in and out, and
// returns when it is over, or has to be, or in is at its end: then kcodex is
// gone, however it went. The program is to end at once then, by returning
// from main: that is how a script is stopped that nothing else can stop.
//
// It makes the process one for a script: so much memory, two processors, no
// large stacks. A program calls it first thing, when it was started for this
// (Host), and does nothing else.
func Serve(in io.Reader, out io.Writer) {
	// Two: the script has one, whatever it does, and on the other Go takes
	// back memory, and serve looks after the script.
	runtime.GOMAXPROCS(2)
	debug.SetMaxStack(maxStack)
	serve(in, out, true)
}

// serve is Serve. alone says that the process is the script's.
func serve(in io.Reader, out io.Writer, alone bool) {
	p := &pipe{out: newSpeaker(out), answers: make(chan message, 1), over: make(chan struct{})}
	p.out.say(message{Type: msgReady, Protocol: protocol}, true)
	from := newListener(in)
	m, err := from.next()
	if err != nil || m.Type != msgRun || m.Script == nil {
		return
	}
	s := m.Script
	limits := s.Limits.orDefault()
	if alone {
		// Go takes back memory more often as it nears this, and lets it be
		// passed: what stops a script is watch. Without, one that holds 130 MB
		// is let to grow to 260 before Go looks what of that is in use.
		debug.SetMemoryLimit(int64(limits.Memory / 8 * 7))
	}
	ctx, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	var e *engine
	e = newEngine(ctx, s.Source, s.Tools, limits, p, func(reason error) {
		p.end(reason, nil)
		e.vm.Interrupt(reason)
	})
	e.watch.alone = alone
	defer e.vm.Interrupt(context.Canceled) // of use only where this is no process, in a test
	go func() {
		defer func() {
			if v := recover(); v != nil {
				p.end(fmt.Errorf("the script engine panicked: %v", v), nil)
			}
		}()
		err := e.script(s.Source)
		p.end(err, p.errs)
	}()
	go func() {
		for {
			m, err := from.next()
			switch {
			case err != nil:
				p.leave()
				return
			case m.Type == msgAnswer:
				p.answers <- m
			case m.Type == msgReply:
				e.arrive(arrival{id: m.ID, reply: Reply{Data: m.Data, Text: m.Text, Failed: m.Failed}})
				e.watch.check() // it may be a lot, and the script not be computing
			}
		}
	}()
	there := time.NewTicker(alive)
	defer there.Stop()
	for {
		select {
		case <-there.C:
			p.out.say(message{Type: msgAlive}, true)
		case <-p.over:
			return
		}
	}
}

// pipe is a script's world where the run is in another process: each thing goes to the run
// at the other end, which has the tools and keeps the books. What the script
// is to have an answer to, it waits for.
type pipe struct {
	out     *speaker
	answers chan message
	errs    []string // unseen: the script's goroutine only

	leaving sync.Once
	over    chan struct{}
}

// end tells how the script ended. If it is told twice, for the script was
// stopped and then ended of it, kcodex hears the first, and no more.
func (p *pipe) end(err error, unseen []string) {
	p.out.say(endOf(err, unseen), true)
	p.leave()
}

func (p *pipe) leave() { p.leaving.Do(func() { close(p.over) }) }

func (p *pipe) ask(m message) message {
	p.out.say(m, true)
	select {
	case a := <-p.answers:
		return a
	case <-p.over:
		return message{None: true}
	}
}

func (p *pipe) show(text string) {
	for i, t := range pieces(text) {
		m := message{Type: msgShow, Text: t}
		if i > 0 {
			m.Type = msgMore
		}
		p.out.say(m, false)
	}
}

func (p *pipe) picture(dataURL string) {
	if len(dataURL) > maxPayload {
		p.show(fmt.Sprintf("(A picture of %s is not shown: %s is the most.)", size(len(dataURL)), size(maxPayload)))
		return
	}
	p.out.say(message{Type: msgPicture, Text: dataURL}, false)
}

func (p *pipe) call(id, tool int, input string) {
	p.out.say(message{Type: msgCall, ID: id, Tool: tool, Text: input}, true)
}

func (p *pipe) got(id int) bool {
	p.out.say(message{Type: msgGot, ID: id}, false)
	return true
}

func (p *pipe) put(key, value string) (wrong string) {
	if err := fits(key, value); err != nil { // before all of it goes over
		return err.Error()
	}
	return p.ask(message{Type: msgPut, Key: key, Text: value}).Text
}

func (p *pipe) get(key string) (value string, ok bool) {
	a := p.ask(message{Type: msgGet, Key: short(key, maxKey)})
	return a.Text, !a.None
}

func (p *pipe) notify(text string)   { p.ask(message{Type: msgNotify, Text: text}) }
func (p *pipe) handOver()            { p.out.say(message{Type: msgYield}, true) }
func (p *pipe) docs() string         { return p.ask(message{Type: msgDocs}).Text }
func (p *pipe) unseen(errs []string) { p.errs = errs }
func (p *pipe) waits()               { p.out.out() }
