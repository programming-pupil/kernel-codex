package unifiedexec

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/models"
)

// The tests here run commands made of goroutines, in a synctest bubble:
// the clock is fake, and a command that "runs" 30 s takes no time. A real
// process cannot run in a bubble: a goroutine waiting on its pipe is not
// blocked as the bubble counts it, so the fake clock would never move.
// command_unix_test.go runs real ones.

// fake is a command a test scripts: it writes, exits, and records the
// signals it gets. Killing it ends it, with 137, as SIGKILL would.
type fake struct {
	*command
	interrupts atomic.Int32
	killed     atomic.Bool
	exitOnce   sync.Once
	closeOnce  sync.Once
}

func newFake() *fake {
	f := &fake{command: newCommand()}
	f.interrupt = func() error { f.interrupts.Add(1); return nil }
	f.kill = func() error { f.killed.Store(true); f.end(137); return nil }
	return f
}

// exitWith has the command exit with code, if it has not yet.
func (f *fake) exitWith(code int) { f.exitOnce.Do(func() { f.exit(code) }) }

// end has the command exit with code and close its output.
func (f *fake) end(code int) {
	f.exitWith(code)
	f.closeOnce.Do(func() { close(f.closed) })
}

func (f *fake) say(s string) { f.write([]byte(s)) }

// fakeManager returns a Manager whose commands are the fakes the test
// queues with next.
type fakeStarts struct {
	mu    sync.Mutex
	queue []*fake
}

func fakeManager(t *testing.T) (*Manager, *fakeStarts) {
	m := NewManager()
	fs := &fakeStarts{}
	m.start = func(line, dir string) (*command, error) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if len(fs.queue) == 0 {
			t.Fatalf("started %q, but no fake is queued", line)
		}
		f := fs.queue[0]
		fs.queue = fs.queue[1:]
		return f.command, nil
	}
	t.Cleanup(m.Close)
	return m, fs
}

// next queues a new fake, the command the next Exec starts, and returns
// it.
func (fs *fakeStarts) next() *fake {
	f := newFake()
	fs.mu.Lock()
	fs.queue = append(fs.queue, f)
	fs.mu.Unlock()
	return f
}

func TestExecReturnsOnceTheCommandExits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f := fs.next()
		go func() {
			time.Sleep(time.Second)
			f.say("hi\n")
			f.end(0)
		}()
		out, err := m.Exec(t.Context(), "echo hi", "/w", DefaultExecYield)
		if err != nil {
			t.Fatal(err)
		}
		if out.Wall != time.Second || out.SessionID != 0 || out.ExitCode != 0 || out.text != "hi\n" {
			t.Errorf("got %+v, want 1 s, exited 0, hi", out)
		}
		if out.OriginalTokens != 2 || len(out.ChunkID) != 6 {
			t.Errorf("tokens %d, chunk %q", out.OriginalTokens, out.ChunkID)
		}
		if l := m.List(); len(l) != 0 {
			t.Errorf("a command that exited stays: %v", l)
		}
	})
}

func TestExecYieldsAndPollsGetTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f := fs.next()
		go func() {
			f.say("building\n")
			time.Sleep(30 * time.Second)
			f.say("done\n")
			f.end(0)
		}()
		out, err := m.Exec(t.Context(), "make", "/w", DefaultExecYield)
		if err != nil {
			t.Fatal(err)
		}
		if out.Wall != 10*time.Second || out.SessionID != 1000 || out.text != "building\n" {
			t.Fatalf("got %+v, want 10 s, session 1000, building", out)
		}
		if l := m.List(); !slices.Equal(l, []Info{{1000, "make", true}}) {
			t.Errorf("List = %v", l)
		}
		// A poll waits 5 s at least, whatever it asks.
		out, err = m.Write(t.Context(), 1000, "", DefaultWriteYield)
		if err != nil || out.Wall != 5*time.Second || out.SessionID != 1000 || out.text != "" {
			t.Fatalf("first poll: %+v, %v", out, err)
		}
		out, err = m.Write(t.Context(), 1000, "", time.Minute)
		if err != nil || out.Wall != 15*time.Second || out.SessionID != 0 || out.ExitCode != 0 || out.text != "done\n" {
			t.Fatalf("second poll: %+v, %v", out, err)
		}
		if _, err := m.Write(t.Context(), 1000, "", 0); !errors.Is(err, UnknownSessionError{1000}) {
			t.Errorf("poll after it exited: %v", err)
		}
	})
}

func TestYieldIsClamped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		fs.next()
		fs.next()
		for _, c := range []struct {
			yield, want time.Duration
		}{{0, 250 * time.Millisecond}, {time.Hour, 30 * time.Second}} {
			out, err := m.Exec(t.Context(), "sleep", "/w", c.yield)
			if err != nil || out.Wall != c.want {
				t.Errorf("exec %v: waited %v, want %v (%v)", c.yield, out.Wall, c.want, err)
			}
		}
		for _, c := range []struct {
			chars       string
			yield, want time.Duration
		}{
			{"", time.Hour, 5 * time.Minute},
			{"", 6 * time.Second, 6 * time.Second},
			{"\u0003", 0, 250 * time.Millisecond},
			{"\u0003", time.Hour, 30 * time.Second},
		} {
			out, err := m.Write(t.Context(), 1000, c.chars, c.yield)
			if err != nil || out.Wall != c.want {
				t.Errorf("write %q %v: waited %v, want %v (%v)", c.chars, c.yield, out.Wall, c.want, err)
			}
		}
	})
}

func TestExitedButOutputHeldOpenWaits50ms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f := fs.next()
		go func() {
			time.Sleep(time.Second)
			f.exitWith(0) // something it started holds the output: no close
		}()
		out, err := m.Exec(t.Context(), "daemon &", "/w", DefaultExecYield)
		if err != nil || out.Wall != time.Second+50*time.Millisecond || out.SessionID != 0 {
			t.Errorf("got %+v, %v; want exited, after 1.05 s", out, err)
		}
		if !f.killed.Load() {
			t.Error("what it started was not stopped once it exited")
		}
	})
}

// TestExitedAndTheReaderIsBehind: 50 ms after the command exited, what it wrote is
// not read yet. The answer waits for that, but not for a disk that hangs.
func TestExitedAndTheReaderIsBehind(t *testing.T) {
	for behind, want := range map[time.Duration]string{3 * time.Second: "last words\n", time.Hour: ""} {
		synctest.Test(t, func(t *testing.T) {
			m, fs := fakeManager(t)
			f := fs.next()
			f.noMore = func() error {
				go func() {
					time.Sleep(behind)
					f.say("last words\n")
					f.end(0)
				}()
				return nil
			}
			f.exitWith(0)
			begin := time.Now()
			out, err := m.Exec(t.Context(), "make", "/w", DefaultExecYield)
			took := time.Since(begin)
			if d := postExitWait + min(behind, readRestWait); err != nil || out.text != want || out.SessionID != 0 || took != d {
				t.Errorf("%v behind: got %+v, %v, after %v; want %q, after %v", behind, out, err, took, want, d)
			}
			time.Sleep(behind) // its goroutine is to end
		})
	}
}

func TestStoppedTurnLeavesTheCommandAndItsOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f := fs.next()
		go func() {
			time.Sleep(time.Second)
			f.say("half\n")
		}()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second) // the user stops the turn
		defer cancel()
		out, err := m.Exec(ctx, "migrate", "/w", DefaultExecYield)
		if !errors.Is(err, context.DeadlineExceeded) || out.Wall != 3*time.Second || out.SessionID != 1000 {
			t.Fatalf("got %+v, %v; want stopped at 3 s, session 1000", out, err)
		}
		if f.killed.Load() {
			t.Fatal("stopping the turn killed the command")
		}
		out, err = m.Write(t.Context(), 1000, "", 0)
		if err != nil || out.text != "half\n" {
			t.Errorf("the next poll got %+v, %v; want what it wrote before", out, err)
		}
	})
}

func TestWriteInterruptsOrRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f := fs.next()
		f.interrupt = func() error {
			f.interrupts.Add(1)
			go func() { time.Sleep(10 * time.Millisecond); f.say("^C\n"); f.end(130) }()
			return nil
		}
		if _, err := m.Exec(t.Context(), "sleep 30", "/w", 0); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Write(t.Context(), 1000, "y\n", 0); !errors.Is(err, ErrStdinClosed) {
			t.Errorf("writing text: %v, want ErrStdinClosed", err)
		}
		out, err := m.Write(t.Context(), 1000, "\u0003", 0)
		if err != nil || out.ExitCode != 130 || out.SessionID != 0 || out.text != "^C\n" || f.interrupts.Load() != 1 {
			t.Errorf("interrupt: %+v, %v", out, err)
		}
		if _, err := m.Write(t.Context(), 4242, "", 0); err == nil || err.Error() != "Unknown process id 4242" {
			t.Errorf("unknown session: %v", err)
		}
	})
}

func TestSessionIDsCountUpAndAreNotReused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		var ids []int
		for range 3 {
			fs.next()
			out, _ := m.Exec(t.Context(), "sleep", "/w", 0)
			ids = append(ids, out.SessionID)
		}
		fs.next().end(0) // exits before it is stored: takes no number
		if out, _ := m.Exec(t.Context(), "true", "/w", 0); out.SessionID != 0 {
			t.Errorf("a command that exited at once got session %d", out.SessionID)
		}
		m.TerminateAll()
		fs.next()
		out, _ := m.Exec(t.Context(), "sleep", "/w", 0)
		if ids = append(ids, out.SessionID); !slices.Equal(ids, []int{1000, 1001, 1002, 1003}) {
			t.Errorf("IDs %v", ids)
		}
	})
}

func TestFullTableStopsTheLeastRecentlyUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		fakes := map[int]*fake{}
		run := func() int { // starts a command that runs on, returns its session
			f := fs.next()
			out, err := m.Exec(t.Context(), "sleep", "/w", 0)
			if err != nil || out.SessionID == 0 {
				t.Fatalf("exec: %+v, %v", out, err)
			}
			fakes[out.SessionID] = f
			return out.SessionID
		}
		for range maxSessions {
			run() // 1000…1063, each used 250 ms after the one before
		}
		if _, err := m.Write(t.Context(), 1002, "", 0); err != nil { // 1002: used last
			t.Fatal(err)
		}
		fakes[1002].end(0) // exited, but used recently: protected
		fakes[1005].end(0) // exited, used long ago

		has := func(id int) bool { return slices.ContainsFunc(m.List(), func(i Info) bool { return i.ID == id }) }
		run() // 1064: room made by the oldest exited one, not among the 8 used last
		if has(1005) || !has(1002) || !has(1000) || len(m.List()) != maxSessions {
			t.Fatalf("after 1064: 1005 %v, 1002 %v, 1000 %v, %d sessions", has(1005), has(1002), has(1000), len(m.List()))
		}
		run() // 1065: no old one exited; the oldest running goes, killed
		if has(1000) || !fakes[1000].killed.Load() {
			t.Error("1000, used longest ago, was not stopped")
		}
	})
}

// A session a call waits on is never stopped to make room: the table is
// set up by hand, the times and the waiting made up.
func TestEvictSkipsSessionsInUse(t *testing.T) {
	m := NewManager()
	t0 := time.Now()
	for i := range maxSessions {
		s := &session{id: 1000 + i, cmd: newFake().command, lastUsed: t0.Add(time.Duration(i) * time.Second), busy: make(chan struct{}, 1)}
		m.sessions[s.id] = s
	}
	m.sessions[1000].busy <- struct{}{} // a poll waits on 1000
	m.sessions[1001].busy <- struct{}{}
	if s := m.evict(); s == nil || s.id != 1002 {
		t.Errorf("evicted %v, want 1002", s)
	}
	close(m.sessions[1003].cmd.exited) // exited, but in use
	m.sessions[1003].busy <- struct{}{}
	if s := m.evict(); s == nil || s.id != 1002 {
		t.Errorf("evicted %v, want 1002: 1003 has exited but is in use", s)
	}
	for id := 1000; id < 1000+maxSessions-protectedSessions; id++ {
		select {
		case m.sessions[id].busy <- struct{}{}:
		default:
		}
	}
	if s := m.evict(); s != nil {
		t.Errorf("evicted %d, though all but the protected are in use", s.id)
	}
}

func TestTerminateAllAndClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		a, b := fs.next(), fs.next()
		for _, line := range []string{"a", "b"} {
			if _, err := m.Exec(t.Context(), line, "/w", 0); err != nil {
				t.Fatal(err)
			}
		}
		waiting := make(chan Output)
		go func() {
			out, _ := m.Write(t.Context(), 1001, "", time.Minute)
			waiting <- out
		}()
		synctest.Wait()
		m.TerminateAll()
		if !a.killed.Load() || !b.killed.Load() || len(m.List()) != 0 {
			t.Fatalf("killed %v %v, %d left", a.killed.Load(), b.killed.Load(), len(m.List()))
		}
		if out := <-waiting; out.ExitCode != 137 {
			t.Errorf("the poll waiting got %+v, want exit code 137", out)
		}
		fs.next()
		if out, err := m.Exec(t.Context(), "c", "/w", 0); err != nil || out.SessionID != 1002 {
			t.Errorf("after TerminateAll: %+v, %v", out, err)
		}
		m.Close()
		if _, err := m.Exec(t.Context(), "d", "/w", 0); !errors.Is(err, errClosed) {
			t.Errorf("after Close: %v", err)
		}
	})
}

// TestHanded: a command is the model's to know of once the call that started
// it has answered, or was stopped, and until its end is collected; List has it
// from the start.
func TestHanded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		check := func(when string, list, handed []Info) {
			t.Helper()
			if got := m.List(); !slices.Equal(got, list) {
				t.Errorf("%s: List = %v, want %v", when, got, list)
			}
			if got := m.Handed(); !slices.Equal(got, handed) {
				t.Errorf("%s: Handed = %v, want %v", when, got, handed)
			}
		}
		runs, exited := []Info{{1000, "make", true}}, []Info{{1000, "make", false}}

		f := fs.next()
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			_, _ = m.Exec(t.Context(), "make", "/w", DefaultExecYield)
		}()
		time.Sleep(5 * time.Second)
		check("while its call waits", runs, nil)
		<-answered
		check("once it answered", runs, runs)
		f.end(0)
		synctest.Wait()
		check("once it exited", exited, exited)
		if _, err := m.Write(t.Context(), 1000, "", DefaultWriteYield); err != nil {
			t.Fatal(err)
		}
		check("once its end is collected", nil, nil)

		// The user stops the turn while the call waits: nobody waits for the
		// command any more, and it runs on.
		fs.next()
		ctx, stop := context.WithCancel(t.Context())
		go func() {
			time.Sleep(time.Second)
			stop()
		}()
		out, err := m.Exec(ctx, "make test", "/w", DefaultExecYield)
		if !errors.Is(err, context.Canceled) || out.SessionID != 1001 {
			t.Fatalf("stopped: %+v, %v", out, err)
		}
		runs = []Info{{1001, "make test", true}}
		check("its call stopped", runs, runs)
	})
}

// TestSaysRunsOn: an answer is known by the words it is written with, one
// that says that the command is over is not.
func TestSaysRunsOn(t *testing.T) {
	for _, tt := range []struct {
		output string
		want   bool
	}{
		{Output{SessionID: 1000}.Text(100, models.TruncationPolicy{}), true},
		{"aborted by user\n" + RunsOn(1000), true},
		{Output{ExitCode: 1}.Text(100, models.TruncationPolicy{}), false},
		{"", false},
	} {
		if got := SaysRunsOn(tt.output); got != tt.want {
			t.Errorf("%q: %t", tt.output, got)
		}
	}
}
