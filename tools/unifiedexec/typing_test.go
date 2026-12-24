package unifiedexec

import (
	"context"
	"errors"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// onTTY makes f a command on a terminal, as far as the Manager can tell:
// what is typed goes to typed, and echoes 1 ms later, as a terminal
// echoes it.
func (f *fake) onTTY(typed func(s string)) {
	f.typeIn = func(_ context.Context, s string, _ time.Time) error {
		time.AfterFunc(time.Millisecond, func() { f.say(s) })
		typed(s)
		return nil
	}
	f.hangUp = func() {}
}

// ttyManager returns a Manager whose next command is a fake on a
// terminal, already started as session 1000.
func ttyManager(t *testing.T, typed func(f *fake, s string)) (*Manager, *fake) {
	t.Helper()
	m, fs := fakeManager(t)
	m.startTTY = m.start
	f := fs.next()
	f.onTTY(func(s string) { typed(f, s) })
	out, err := m.ExecTTY(t.Context(), "python3", "/w", 0)
	if err != nil || out.SessionID != 1000 {
		t.Fatalf("ExecTTY: %+v, %v", out, err)
	}
	return m, f
}

// The echo comes first, the answer a while later: one call gets both.
func TestWriteTypesAndAnswersPastTheEcho(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, f := ttyManager(t, func(f *fake, s string) {
			time.AfterFunc(80*time.Millisecond, func() { f.say("42\r\n>>> ") })
		})
		out, err := m.Write(t.Context(), 1000, "print(6*7)\n", DefaultWriteYield)
		if err != nil || out.text != "print(6*7)\n42\r\n>>> " || out.Wall != 250*time.Millisecond || out.SessionID != 1000 {
			t.Errorf("got %+v, %v", out, err)
		}
		if n := f.interrupts.Load(); n != 0 {
			t.Errorf("%d interrupts", n)
		}
	})
}

// On a terminal Ctrl-C is typed: the terminal knows whom to send the
// signal, kcodex does not.
func TestWriteTypesCtrlC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got string
		m, f := ttyManager(t, func(_ *fake, s string) { got += s })
		if _, err := m.Write(t.Context(), 1000, "\u0003", 0); err != nil {
			t.Fatal(err)
		}
		if got != "\u0003" || f.interrupts.Load() != 0 {
			t.Errorf("typed %q, %d interrupts", got, f.interrupts.Load())
		}
	})
}

// What could not be typed is an error, and loses nothing the command
// wrote.
func TestWriteSaysWhatWasNotTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, f := ttyManager(t, nil)
		f.typeIn = func(_ context.Context, s string, deadline time.Time) error {
			f.say("still building\r\n")
			time.Sleep(time.Until(deadline))
			return InputNotTakenError{Taken: 1022, Total: len(s)}
		}
		var not InputNotTakenError
		out, err := m.Write(t.Context(), 1000, string(make([]byte, 2000)), 0)
		if !errors.As(err, &not) || not != (InputNotTakenError{1022, 2000}) || out.Wall != minYield {
			t.Fatalf("got %+v, %v", out, err)
		}
		if out, err = m.Write(t.Context(), 1000, "", 0); err != nil || out.text != "still building\r\n" {
			t.Errorf("the next poll got %+v, %v", out, err)
		}
	})
}

// A command that exits as it is typed at: its last output and its exit
// code are the answer, not the failed write.
func TestWriteAtACommandThatExits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, f := ttyManager(t, nil)
		f.typeIn = func(context.Context, string, time.Time) error {
			time.AfterFunc(time.Millisecond, func() { f.say("bye\r\n"); f.end(3) })
			return syscall.EIO
		}
		out, err := m.Write(t.Context(), 1000, "y\n", 0)
		if err != nil || out.ExitCode != 3 || out.SessionID != 0 || out.text != "bye\r\n" {
			t.Errorf("got %+v, %v", out, err)
		}
	})
}

// Stopping a command on a terminal: its terminal is closed first, and it
// has hangUpWait to clean up; then it is killed.
func TestStopHangsUpThenKills(t *testing.T) {
	for _, tt := range []struct {
		name  string
		exits time.Duration // after the hang-up; 0: it ignores it
		want  time.Duration // when it is killed
	}{
		{"exits on it", 30 * time.Millisecond, 30 * time.Millisecond},
		{"ignores it", 0, hangUpWait},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, f := ttyManager(t, nil)
				begin := time.Now()
				var hungUp, killed time.Duration = -1, -1
				f.hangUp = func() {
					hungUp = time.Since(begin)
					if tt.exits > 0 {
						time.AfterFunc(tt.exits, func() { f.end(129) })
					}
				}
				kill := f.kill
				f.kill = func() error { killed = time.Since(begin); return kill() }
				m.TerminateAll()
				if hungUp != 0 || killed != tt.want {
					t.Errorf("hung up at %v, killed at %v; want 0, %v", hungUp, killed, tt.want)
				}
			})
		})
	}
}
