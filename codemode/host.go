package codemode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// Lesson 74: a script in a process of its own. What it does there to the
// memory, the processor, the engine, it does to nobody else: the system ends
// the process, whatever the script is at, and that is all. Codex has a
// process for its scripts too (codex-code-mode-host), one for all of them.

// Host is how a script gets a process of its own: by starting a program that
// then calls Serve, and nothing else. That is best the program that runs,
// started once more: there is no other file that may be missing, or be of
// another version.
type Host struct {
	// Path is the program, and Args what it is told, so that it knows what it
	// is started for.
	Path string
	Args []string
	// Around, if not nil, is what stands before Path and Args, for the system to hold the program to the two pipes it
	// has (cage.Bare); none of it: it runs without. Lesson 120.
	Around func(path string) []string

	start func() (*process, error) // tests; nil: a process
}

// Check starts the program once, and says what is wrong if it is no host for
// scripts. It takes a few milliseconds.
func (h *Host) Check(ctx context.Context) error {
	p, err := h.open()
	if err != nil {
		return fmt.Errorf("it cannot be started: %w", err)
	}
	defer p.reap()
	defer context.AfterFunc(ctx, func() { p.end(context.Cause(ctx)) })()
	return p.greet()
}

// process is what a script runs in, seen from here.
type process struct {
	pid     int // 0: it is none, in a test
	say     *speaker
	from    *listener
	kill    func()        // ends it at once; it may be called again
	telling chan struct{} // holds one: somebody tells it something
	wait    func() string // waits until it is gone, and says how it went, in a few words

	mu  sync.Mutex
	why error // what it was ended for, if it was
}

func (h *Host) open() (*process, error) {
	if h.start != nil {
		return h.start()
	}
	path, err := filepath.Abs(h.Path) // it is started elsewhere
	if err != nil {
		return nil, err
	}
	args := append([]string{path}, h.Args...)
	if h.Around != nil {
		if real, err := filepath.EvalSymlinks(path); err == nil { // the system goes by that one
			args[0] = real
		}
		args = append(h.Around(args[0]), args...)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = environment(cmd.Environ())
	apart(cmd)
	last := &tail{most: 8 << 10}
	cmd.Stderr = last
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := newProcess(in, out, func() { _ = cmd.Process.Kill() }, func() string {
		return howItWent(cmd.Wait(), last.String())
	})
	p.pid = cmd.Process.Pid
	return p, nil
}

func newProcess(in io.Writer, out io.Reader, kill func(), wait func() string) *process {
	return &process{say: newSpeaker(in), from: newListener(out), kill: kill, wait: sync.OnceValue(wait), telling: make(chan struct{}, 1)}
}

// environment is what a script's process gets of env, the environment of
// this one: the time zone. A script has no way to look at it, and yet: a key
// that is not there, nobody takes. Codex hands its host all but nine
// variables; OPENAI_API_KEY is not one of the nine.
func environment(env []string) []string {
	out := []string{"GOTRACEBACK=none"} // if it dies, one line says of what
	for _, v := range env {
		if strings.HasPrefix(v, "TZ=") {
			out = append(out, v)
		}
	}
	return out
}

// tail keeps the start of what a process writes on stderr: what it died of
// comes first there. Nothing is ever refused, or it would die of that.
type tail struct {
	most int
	mu   sync.Mutex
	b    bytes.Buffer
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b.Write(p[:min(len(p), t.most-t.b.Len())])
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.b.String()
}

// fatal is Go's last word: "fatal error: stack overflow".
var fatal = regexp.MustCompile(`(?m)^(?:fatal error|panic): (.*)$`)

// howItWent says what a process ended with: err is what waiting for it gave,
// last what it wrote on stderr.
func howItWent(err error, last string) string {
	if m := fatal.FindStringSubmatch(last); m != nil {
		return short(m[1], 200)
	}
	if err != nil {
		return err.Error() // "signal: killed", "exit status 2"
	}
	return "it just ended"
}

// end ends the process, for reason, if it has not been for another.
func (p *process) end(reason error) {
	p.mu.Lock()
	if p.why == nil {
		p.why = reason
	}
	p.mu.Unlock()
	p.kill()
}

func (p *process) reap() string {
	p.kill()
	return p.wait()
}

// errSilent is a process that lives, and does nothing it is there for.
var errSilent = fmt.Errorf("the process of the script said nothing for %v, and was ended", silence)

// tell sends m. If the process does not take it, it is ended. The time for
// that begins when it is m's turn: twenty results of 4 MB that are there at
// once wait for each other, and that is no silence of the process. Lesson 75.
func (p *process) tell(m message) {
	p.telling <- struct{}{}
	defer func() { <-p.telling }()
	defer time.AfterFunc(silence, func() { p.end(errSilent) }).Stop()
	p.say.say(m, true)
}

// hear is the next message. The error says what became of the process: it is
// gone then, or about to be.
func (p *process) hear() (message, error) {
	quiet := time.AfterFunc(silence, func() { p.end(errSilent) })
	m, err := p.from.next()
	quiet.Stop()
	if err == nil {
		return m, nil
	}
	return m, p.lost(err)
}

// lost is what to say of a process that says nothing more, or nonsense.
func (p *process) lost(err error) error {
	if errors.Is(err, io.EOF) {
		// A process that ends closes its files first, and is gone a moment
		// later. Killed in between, it would have died of that, whatever it
		// was: /usr/bin/true was seen to. So it is let go by itself, if it
		// goes. Lesson 75.
		defer time.AfterFunc(grace, p.kill).Stop()
	} else {
		p.kill()
	}
	how := p.wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	var nonsense errNonsense
	switch {
	case p.why != nil:
		return p.why
	case errors.As(err, &nonsense):
		return fmt.Errorf("the process of the script sent %s, and was ended", nonsense.what)
	}
	return errDied{how}
}

// errDied is a process that ended before its script did.
type errDied struct{ how string }

func (e errDied) Error() string { return "the process of the script died: " + e.how }

// guard ends the process if it takes more memory than the script may, and
// runtimeMemory. It looks after itself too (watch), and mostly that is
// first, and says so in time. But while Go moves half a gigabyte, for a
// string that doubles, or stops all there is to take back memory, nobody in
// there looks at anything. From here it can be seen all the time, and ended.
func (p *process) guard(most uint64, over <-chan struct{}) {
	last, pause := uint64(0), tick
	for {
		select {
		case <-over:
			return
		case <-time.After(pause):
		}
		now, ok := procgroup.Resident(p.pid)
		if !ok {
			return // it is gone, or none
		}
		if now > most+runtimeMemory {
			p.end(tooMuch{most})
			return
		}
		if now != last {
			pause = tick
		} else { // it waits: there is no need to look so often
			pause = min(2*pause, 10*tick)
		}
		last = now
	}
}

// greet waits for the process to say that it is there.
func (p *process) greet() error {
	m, err := p.hear()
	switch {
	case err != nil:
		return err
	case m.Type != msgReady:
		return fmt.Errorf("it is no host for scripts: it began with %q", short(m.Type, 80))
	case m.Protocol != protocol:
		return fmt.Errorf("it is of another version (%d, not %d): the file was replaced, start this program again", m.Protocol, protocol)
	}
	return nil
}

// hosted runs s in a process of h, and tells done how it ended, as an engine
// here does. It returns when the process is gone.
func (r *run) hosted(h *Host, s Script, done chan<- error) {
	p, err := h.open()
	if err != nil {
		var path *fs.PathError // where the program is says nothing to a model
		if errors.As(err, &path) {
			err = path.Err
		}
		done <- fmt.Errorf("the script did not run, not a line of it: no process could be started for it (%w)", err)
		return
	}
	defer p.reap()
	defer context.AfterFunc(r.ctx, func() { p.end(context.Cause(r.ctx)) })()
	err = p.greet()
	if r.ctx.Err() != nil { // stopped before it began: then it does not
		err = context.Cause(r.ctx)
	}
	if err != nil {
		done <- fmt.Errorf("the script did not run, not a line of it: %w", err)
		return
	}
	r.reply = func(id int, reply Reply) {
		if r.ctx.Err() == nil { // a call that ctx stopped has failed: the script is not to hear of it
			p.tell(message{Type: msgReply, ID: id, Data: reply.Data, Text: reply.Text, Failed: reply.Failed})
		}
	}
	// The calls start in the order the script makes them, and may be held up:
	// a script whose turn is over waits for the next. What else it says is
	// heard meanwhile.
	starts := make(chan func(), r.limits.Calls)
	defer close(starts)
	go func() {
		for start := range starts {
			func() {
				defer func() {
					if v := recover(); v != nil {
						p.end(fmt.Errorf("the script engine panicked: %v", v))
					}
				}()
				start()
			}()
		}
	}()
	over := make(chan struct{})
	defer close(over)
	go p.guard(r.limits.Memory, over)
	p.tell(message{Type: msgRun, Script: &program{Source: s.Source, Tools: known(s.Tools), Limits: r.limits}})
	for {
		m, err := p.hear()
		switch {
		case err == nil && m.Type == msgEnd:
			r.unseen(m.Unseen)
			err = m.err()
			fallthrough
		case err != nil:
			if errors.As(err, new(errDied)) {
				err = fmt.Errorf("%w. No other script is affected, and what was stored is still there", err)
			}
			done <- err
			return
		}
		if err := r.heed(m, p, starts); err != nil {
			p.end(err)
			done <- p.lost(err)
			return
		}
	}
}

// heed does what m asks for. An error is a message that cannot be: the
// process does not follow its own rules, and nothing it says counts any more.
func (r *run) heed(m message, p *process, starts chan<- func()) error {
	switch m.Type {
	case msgShow:
		r.show(m.Text)
	case msgMore:
		r.more(m.Text)
	case msgPicture:
		r.picture(m.Text)
	case msgCall:
		r.mu.Lock()
		next := len(r.calls)
		r.mu.Unlock()
		switch {
		case m.ID != next || next >= r.limits.Calls:
			return errNonsense{fmt.Sprintf("the call %d, after %d calls", m.ID, next)}
		case m.Tool < 0 || m.Tool >= len(r.tools):
			return errNonsense{fmt.Sprintf("a call of the tool %d, and there are %d", m.Tool, len(r.tools))}
		}
		if start := r.enter(m.Tool, m.Text); start != nil {
			starts <- start // there is room for all there may be
		}
	case msgGot:
		if !r.owes(m.ID) {
			return errNonsense{fmt.Sprintf("that it has the reply %d, which it was not given", m.ID)}
		}
		r.got(m.ID)
	case msgPut:
		p.tell(message{Type: msgAnswer, Text: r.put(m.Key, m.Text)})
	case msgGet:
		v, ok := r.get(m.Key)
		p.tell(message{Type: msgAnswer, Text: v, None: !ok})
	case msgNotify:
		r.notify(m.Text)
		p.tell(message{Type: msgAnswer})
	case msgYield:
		r.handOver()
	case msgDocs:
		p.tell(message{Type: msgAnswer, Text: r.docs()})
	case msgAlive:
	default:
		return errNonsense{fmt.Sprintf("a message of the type %q, and there is none", short(m.Type, 80))}
	}
	return nil
}

// owes says whether the call id has a reply that the script has not said it
// has.
func (r *run) owes(id int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return id >= 0 && id < len(r.calls) && r.calls[id].done && !r.calls[id].seen
}
