package pluginhost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Most of what can go wrong between kcodex and a plugin is tried here in
// pipes, with a goroutine for a plugin and a clock that costs no time.

// pipe is one of the system's: what is written can be read after the end that
// wrote it is gone.
type pipe struct {
	mu   sync.Mutex
	cond *sync.Cond
	b    bytes.Buffer
	end  bool
}

func newPipe() *pipe {
	p := &pipe{}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *pipe) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.end {
		return 0, io.ErrClosedPipe
	}
	defer p.cond.Broadcast()
	return p.b.Write(b)
}

func (p *pipe) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.b.Len() == 0 && !p.end {
		p.cond.Wait()
	}
	return p.b.Read(b)
}

func (p *pipe) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.end = true
	p.cond.Broadcast()
	return nil
}

// fake is a plugin: a goroutine that has the ends of two pipes.
type fake struct {
	in     *bufio.Reader
	out    io.Writer
	killed chan struct{} // closed: were it a process, it would be gone
	memory atomic.Uint64
}

const hello = `{"type":"ready","protocol":1}` + "\n"

// asked waits for a question. ok is false once there are no more.
func (f *fake) asked() (m message, ok bool) {
	line, err := f.in.ReadBytes('\n')
	if err != nil {
		return m, false
	}
	if err := json.Unmarshal(line, &m); err != nil {
		panic(err)
	}
	return m, true
}

func (f *fake) says(text string) { _, _ = io.WriteString(f.out, text) }

func (f *fake) answer(id int, text string) {
	_ = json.NewEncoder(f.out).Encode(message{Type: msgLine, ID: id, Text: text})
}

// opens has a new fake for every start, and counts them.
func opens(starts *int, f func(*fake)) func(Plugin) (*process, error) {
	return func(Plugin) (*process, error) {
		*starts++
		in, out := newPipe(), newPipe()
		me := &fake{in: bufio.NewReader(in), out: out, killed: make(chan struct{})}
		exited := make(chan struct{})
		go func() {
			f(me)
			out.Close()
			close(exited)
		}()
		return &process{
			in: in, out: out, exited: exited, memory: func() uint64 { return me.memory.Load() },
			stop: func(wait time.Duration) {
				in.Close()
				select {
				case <-exited:
				case <-time.After(wait):
				}
				close(me.killed)
				out.Close()
			},
			reap: func() (string, string) { return "exit status 1", "" },
		}, nil
	}
}

// screen is what a Host has shown.
type screen struct {
	mu    sync.Mutex
	lines []string
}

func (s *screen) show(l Line) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.Err != nil {
		l.Text = "! " + l.Err.Error()
	}
	s.lines = append(s.lines, l.Plugin+": "+l.Text)
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.lines, "\n")
}

func one(open func(Plugin) (*process, error)) (*Host, *screen) {
	s := &screen{}
	return newHost([]Plugin{{Name: "p"}}, DefaultLimits, open, s.show), s
}

// echo answers every question with the model's name.
func echo(f *fake) {
	f.says(hello)
	for {
		m, ok := f.asked()
		if !ok {
			return
		}
		f.answer(m.ID, m.State.Model)
	}
}

func TestLines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts := 0
		h, s := one(opens(&starts, echo))
		if h.Settle(time.Minute) != nil {
			t.Error("there is nothing to wait for yet")
		}
		if starts != 0 {
			t.Error("started, and nobody has asked for anything")
		}
		for _, model := range []string{"a", "a", "", "a", "b\x1b]52;c;eA==\a\nc", strings.Repeat("é", 300)} {
			h.Update(State{Model: model})
			if busy := h.Settle(time.Minute); busy != nil {
				t.Errorf("%q: %q", model, busy)
			}
		}
		h.Close()
		want := "p: a\np: a\np: b]52;c;eA== c\np: " + strings.Repeat("é", 200) + "…" // not the same twice, nor an empty one
		if s.String() != want {
			t.Errorf("shown:\n%s\nwant:\n%s", s, want)
		}
		if starts != 1 {
			t.Errorf("started %d times", starts)
		}
	})
}

// TestNewest: what happens while a plugin is busy is asked about once, and
// the newest of it.
func TestNewest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked []int
		starts := 0
		h, _ := one(opens(&starts, func(f *fake) {
			f.says(hello)
			for {
				m, ok := f.asked()
				if !ok {
					return
				}
				asked = append(asked, m.State.Requests)
				time.Sleep(300 * time.Millisecond)
				f.answer(m.ID, "x")
			}
		}))
		for i := range 10 { // one every 100 ms
			h.Update(State{Requests: i})
			time.Sleep(100 * time.Millisecond)
		}
		if busy := h.Settle(time.Second); busy != nil {
			t.Errorf("%q", busy)
		}
		h.Close()
		if len(asked) > 5 || asked[0] != 0 || asked[len(asked)-1] != 9 || !slices.IsSorted(asked) {
			t.Errorf("asked about %d", asked)
		}
	})
}

// TestTrouble: whatever a plugin does, somebody hears of it, in time, and it
// is gone then.
func TestTrouble(t *testing.T) {
	forever := func(f *fake) { <-f.killed }
	says := func(text string) func(*fake) {
		return func(f *fake) {
			f.says(text)
			<-f.killed
		}
	}
	answers := func(text string) func(*fake) {
		return func(f *fake) {
			f.says(hello)
			f.asked()
			f.says(text)
			<-f.killed
		}
	}
	for _, c := range []struct {
		name string
		f    func(*fake)
		want string
		in   time.Duration
	}{
		{"never says a word", forever, "it did not say that it is ready within 5s", 5 * time.Second},
		{"half a word", says(`{"type":"rea`), "it did not say that it is ready within 5s", 5 * time.Second},
		{"another version", says(`{"type":"ready","protocol":2}` + "\n"), "it speaks version 2, and this is version 1", 0},
		{"something for a person", says("Loading…\n"), `it said "Loading…", and that is no message. Its stdout is for answers`, 0},
		{"JSON that is none", says(`{"kind":"ready"}` + "\n"), "and that is no message", 0},
		{"an answer first", says(`{"type":"line","id":1}` + "\n"), `it said a "line" first`, 0},
		{"no answer", answers(""), "it did not answer within 1s", time.Second},
		{"half an answer", answers(`{"type":"line","id":1,"text":"ma`), "it did not answer within 1s", time.Second},
		{"another question's answer", answers(`{"type":"line","id":7}` + "\n"), "it said the answer to question 7, and was asked question 1", 0},
		{"no end", answers(strings.Repeat("x", 1<<20)), "it said a line of more than 64 KB", 0},
		{"no answer, but a word", answers(`{"type":"note"}` + "\n"), `it said a "note", and was asked for a "line"`, 0},
		{"two answers", answers(strings.Repeat(`{"type":"line","id":1}`+"\n", 2)), `it said a "line", and nobody had asked`, 0},
		{"it dies", func(f *fake) { f.says(hello); f.asked() }, "it ended: exit status 1", 0},
		{"it dies at once", func(*fake) {}, "it ended: exit status 1", 0},
		{"too much memory", func(f *fake) { f.says(hello); f.memory.Store(1 << 40); <-f.killed }, "it took more than 256 MB of memory", tick},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				starts := 0
				h, s := one(opens(&starts, c.f))
				defer h.Close()
				start := time.Now()
				h.Update(State{})
				if busy := h.Settle(time.Minute); busy != nil {
					t.Errorf("not done after a minute")
				}
				synctest.Wait() // two answers: the second is heard on its own
				if took := time.Since(start); took != c.in {
					t.Errorf("it took %v, want %v", took, c.in)
				}
				if got := s.String(); !strings.HasPrefix(got, "p: ! ") || !strings.Contains(got, c.want) || strings.Contains(got, "\n") {
					t.Errorf("shown:\n%s\nwant:\n%s", got, c.want)
				}
			})
		})
	}
}

// full is a pipe that nobody reads from, and that is full.
type full struct {
	open  context.Context
	close func()
}

func (f full) Write([]byte) (int, error) { <-f.open.Done(); return 0, io.ErrClosedPipe }
func (f full) Close() error              { f.close(); return nil }

// TestNeverReads: a plugin that does not read holds up its question, and not
// the clock.
func TestNeverReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts := 0
		start := opens(&starts, func(f *fake) { f.says(hello); <-f.killed })
		open, closed := context.WithCancel(context.Background())
		h, s := one(func(p Plugin) (*process, error) {
			c, err := start(p)
			stop := c.stop
			c.in, c.stop = full{open, closed}, func(wait time.Duration) { closed(); stop(wait) }
			return c, err
		})
		h.Update(State{})
		if busy := h.Settle(time.Minute); busy != nil {
			t.Error("not done after a minute")
			closed()
		}
		h.Close()
		if want := "p: ! it did not answer within 1s, and was ended"; s.String() != want {
			t.Errorf("shown: %s", s)
		}
	})
}

// TestLastWord: an answer counts even if the plugin ended over it. That it
// is gone is said on its own.
func TestLastWord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts := 0
		h, s := one(opens(&starts, func(f *fake) {
			f.says(hello)
			m, _ := f.asked()
			f.answer(m.ID, "the end")
		}))
		h.Update(State{})
		h.Settle(time.Minute)
		synctest.Wait()
		h.Close()
		if want := "p: the end\np: ! it ended: exit status 1"; s.String() != want {
			t.Errorf("shown:\n%s\nwant:\n%s", s, want)
		}
	})
}

// TestStartedAgain: three times a minute, and it is said once that it is not
// any more.
func TestStartedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts := 0
		h, s := one(opens(&starts, func(*fake) {}))
		for range 70 { // one a second
			h.Update(State{})
			h.Settle(time.Minute)
			time.Sleep(time.Second)
		}
		h.Close()
		if starts != 6 {
			t.Errorf("started %d times in 70 seconds, want 6", starts)
		}
		if n := strings.Count(s.String(), "not started again for now: it was started 3 times within 1m0s"); n != 2 {
			t.Errorf("that it is not started is said %d times, want 2:\n%s", n, s)
		}
	})
}

func TestCannotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, s := one(func(Plugin) (*process, error) { return nil, errors.New("no such file") })
		h.Update(State{})
		h.Settle(time.Minute)
		h.Close()
		if want := "p: ! it cannot be started: no such file"; s.String() != want {
			t.Errorf("shown: %s", s)
		}
	})
}

// TestOnlyItself: one that hangs holds up nobody: not Update, not the others.
func TestOnlyItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starts, s := 0, &screen{}
		h := newHost([]Plugin{{Name: "hangs"}, {Name: "works"}}, DefaultLimits, func(p Plugin) (*process, error) {
			if p.Name == "works" {
				return opens(new(int), echo)(p)
			}
			return opens(&starts, func(f *fake) { f.says(hello); <-f.killed })(p)
		}, s.show)
		start := time.Now()
		h.Update(State{Model: "m"})
		synctest.Wait()
		if s.String() != "works: m" || time.Since(start) != 0 {
			t.Errorf("after %v: %s", time.Since(start), s)
		}
		if busy := h.Settle(time.Millisecond); !slices.Equal(busy, []string{"hangs"}) {
			t.Errorf("busy: %q", busy)
		}
		h.Close()
	})
}

// TestClose: whatever a plugin is at, Close ends it, waits for that, and
// nothing is shown any more.
func TestClose(t *testing.T) {
	for name, f := range map[string]func(*fake){
		"starting":  func(f *fake) { <-f.killed },
		"asked":     func(f *fake) { f.says(hello); <-f.killed },
		"idle":      echo,
		"in no way": func(f *fake) { echo(f); <-f.killed }, // its input has ended, and it does not care
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				starts, gone := 0, false
				h, s := one(opens(&starts, func(me *fake) { f(me); gone = true }))
				h.Update(State{Model: "m"})
				time.Sleep(10 * time.Millisecond)
				start := time.Now()
				h.Close()
				synctest.Wait()
				if took := time.Since(start); took > DefaultLimits.Grace {
					t.Errorf("it took %v", took)
				}
				if starts != 1 || !gone {
					t.Errorf("started %d times, gone: %v", starts, gone)
				}
				if strings.Contains(s.String(), "!") {
					t.Errorf("shown: %s", s)
				}
				h.Update(State{Model: "n"}) // nobody is there
				h.Close()
			})
		})
	}
}
