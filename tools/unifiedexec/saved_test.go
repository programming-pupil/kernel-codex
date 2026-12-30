package unifiedexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
)

// saving runs a fake whose output is saved, below a folder of the test's own.
func saving(t *testing.T, m *Manager, fs *fakeStarts, f *spill.Folder) (*fake, Command) {
	t.Helper()
	log := f.New()
	c := fs.next()
	c.log = log
	return c, Command{Line: "fake", Dir: "/", Log: log}
}

// report is what the model gets of out, with 2,000 tokens for it.
func report(out Output) string {
	out.Reader = spill.ByShell
	s, _ := out.Read(DefaultMaxOutputTokens, excerpt.InTokens(2000))
	out.Done()
	return s
}

func files(t *testing.T, f *spill.Folder) []string {
	t.Helper()
	es, err := os.ReadDir(f.Dir())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

// rows are lines from to to, 40 bytes each.
func rows(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "case %05d ok 订单 %05d ............\n", i, i*7)
	}
	return b.String()
}

// A command read four times over: one file has all of it, each answer that is
// cut says which lines it is from, and one that is not says nothing.
func TestSavedAcrossPolls(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f, c := saving(t, m, fs, folder)
		go func() {
			f.say(rows(1, 3))
			time.Sleep(4 * time.Second)
			f.say(rows(4, 2000))
			time.Sleep(minEmptyYield)
			f.say(rows(2001, 4000) + "case 04001") // in the middle of a line
			time.Sleep(minEmptyYield)
			f.say(" ok\n" + rows(4002, 6000))
			f.end(1)
		}()
		out, err := m.Run(t.Context(), c, 500*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if s := report(out); strings.Contains(s, "All of it") || !strings.Contains(s, "case 00003") {
			t.Errorf("three lines: %s", s)
		}
		if got := files(t, folder); len(got) != 0 {
			t.Errorf("three lines made %v", got)
		}
		path := filepath.Join(folder.Dir(), "1.txt")
		for i, want := range []string{
			"This is from line 4 to line 2,000; all of it so far (2,000 lines, 80,000 bytes) is in ",
			"This is from line 2,001 to line 4,001; all of it so far (4,001 lines, 160,010 bytes) is in ",
			// The line it was in the middle of is read to its end.
			"This is from line 4,001 to line 6,000; all of it (6,000 lines, 239,974 bytes) is in ",
		} {
			polled, err := m.Write(t.Context(), out.SessionID, "", minEmptyYield)
			if err != nil {
				t.Fatal(err)
			}
			s := report(polled)
			if want += path + ": search it with rg, or read a part of it with sed -n."; !strings.HasSuffix(s, "\n"+want) {
				t.Errorf("%d. %s\nwant %s", i, s[max(0, len(s)-300):], want)
			}
			if !excerpt.Fits(s, excerpt.Gate(excerpt.InTokens(2000))) {
				t.Errorf("%d. %d tokens: the gate would cut it again", i, excerpt.Tokens(s))
			}
		}
		b, err := os.ReadFile(path)
		if want := rows(1, 4000) + "case 04001 ok\n" + rows(4002, 6000); err != nil || string(b) != want {
			t.Errorf("%v, %d bytes in the file, want %d", err, len(b), len(want))
		}
	})
	if got := files(t, folder); len(got) != 1 {
		t.Errorf("%v are left", got)
	}
}

// Nobody was told of the output: once nobody can ask for it any more, the file
// is gone, whichever way the command left the table.
func TestSavedForNobody(t *testing.T) {
	big := rows(1, 5000)
	for _, tt := range []struct {
		name string
		end  func(*testing.T, *Manager, *fakeStarts, *fake, int)
	}{
		{"it says little more, and ends", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) {
			f.say("bye\n")
			f.end(0)
			out, err := m.Write(t.Context(), id, "", time.Second)
			if err != nil || strings.Contains(report(out), "All of it") {
				t.Errorf("%v, %s", err, report(out))
			}
		}},
		{"the user stops all", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) { m.TerminateAll() }},
		{"the session closes", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) { m.Close() }},
		{"stopped while a call waits for it", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) {
			ctx, stop := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				if out, err := m.Write(ctx, id, "", time.Minute); err == nil {
					out.Done()
				}
			}()
			synctest.Wait()
			m.TerminateAll()
			stop()
			<-done
		}},
		{"stopped, while the answer that it runs on is on its way", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) {
			s := m.lookup(id)
			out, err := m.Write(t.Context(), id, "", minEmptyYield)
			if err != nil || out.SessionID == 0 {
				t.Fatal(out.SessionID, err)
			}
			s.busy <- struct{}{} // the call has not let go yet when they look
			m.TerminateAll()
			<-s.busy
			out.Done()
		}},
		{"stopped, and then the call that held it ends with no answer", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) {
			s := m.lookup(id)
			s.busy <- struct{}{}
			m.TerminateAll()
			m.letGo(s, false)
		}},
		{"others need its place", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) {
			for i := 0; m.lookup(id) != nil; i++ {
				if i > maxSessions {
					t.Fatal("it is still in the table")
				}
				fs.next()
				if _, err := m.Run(t.Context(), Command{Line: "fake", Dir: "/"}, 300*time.Millisecond); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"stopped, and the call that waits for it as well", func(t *testing.T, m *Manager, fs *fakeStarts, f *fake, id int) {
			ctx, stop := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				if _, err := m.Write(ctx, id, "", time.Minute); err == nil {
					t.Error("it has an answer")
				}
			}()
			synctest.Wait()
			f.exitOnce.Do(func() {}) // it does not die at once: only then the call ends first
			go func() { time.Sleep(time.Second); f.exit(137); f.end(137) }()
			go stop()
			m.TerminateAll()
			<-done
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
			synctest.Test(t, func(t *testing.T) {
				m, fs := fakeManager(t)
				f, c := saving(t, m, fs, folder)
				f.say(big)
				out, err := m.Run(t.Context(), c, 300*time.Millisecond)
				if err != nil || out.SessionID == 0 {
					t.Fatal(out.SessionID, err)
				}
				// This answer was thrown away: a turn that was stopped, say.
				out.Done()
				if got := files(t, folder); len(got) != 1 || got[0] != "1.part" {
					t.Errorf("while it runs: %v", got)
				}
				tt.end(t, m, fs, f, out.SessionID)
			})
			if got := files(t, folder); len(got) != 0 {
				t.Errorf("%v are left", got)
			}
		})
	}
}

// Nor does a call that fails before there is a session to ask about.
func TestSavedForNoSession(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(m *Manager, f *fake, c Command) error
		want error
	}{
		{"all is over as it starts", func(m *Manager, f *fake, c Command) error {
			start := m.start
			m.start = func(line, dir string) (*command, error) {
				defer m.Close()
				return start(line, dir)
			}
			_, err := m.Run(context.Background(), c, time.Second)
			return err
		}, errClosed},
		{"it exits at once, and the turn is stopped", func(m *Manager, f *fake, c Command) error {
			ctx, stop := context.WithCancel(context.Background())
			stop()
			f.exitWith(0)
			_, err := m.Run(ctx, c, time.Second)
			return err
		}, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
			synctest.Test(t, func(t *testing.T) {
				m, fs := fakeManager(t)
				f, c := saving(t, m, fs, folder)
				f.say(rows(1, 2000))
				if got := files(t, folder); len(got) != 1 {
					t.Errorf("before: %v", got)
				}
				if err := tt.run(m, f, c); !errors.Is(err, tt.want) {
					t.Errorf("%v, want %v", err, tt.want)
				}
			})
			if got := files(t, folder); len(got) != 0 {
				t.Errorf("%v are left", got)
			}
		})
	}
}

// What a script gets of a command is all there is, up to a megabyte; only what
// is beyond that is it told of, in the place where it is missing.
func TestSavedForAScript(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	synctest.Test(t, func(t *testing.T) {
		for _, n := range []int{5000, 40_000} {
			m, fs := fakeManager(t)
			f, c := saving(t, m, fs, folder)
			f.say(rows(1, n))
			f.end(0)
			out, err := m.Run(t.Context(), c, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			out.Reader = spill.ByShell
			d := out.Data(nil)
			out.Done()
			i := strings.Index(d.Output, "bytes omitted")
			if n == 5000 && (d.Output != rows(1, n) || len(files(t, folder)) != 0) {
				t.Errorf("%d bytes, %v", len(d.Output), files(t, folder))
			}
			if n == 40_000 && (i < 0 || !strings.Contains(d.Output[i:i+300], "All of it (40,000 lines, "+spill.Thousands(int64(len(rows(1, n))))+" bytes) is in "+folder.Dir())) {
				t.Errorf("%.300q", d.Output[max(i, 0):])
			}
		}
	})
}

// TestSavedBeforeRead: whatever an answer has of the output, the file has too,
// however fast the command writes.
func TestSavedBeforeRead(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	c := newCommand()
	c.log = folder.New()
	c.write([]byte(rows(1, 3000)))
	over := make(chan struct{})
	go func() {
		defer close(over)
		for i := 3001; i <= 9000; i++ {
			c.write([]byte(rows(i, i)))
		}
	}()
	for done := false; !done; {
		select {
		case <-over:
			done = true
		default:
		}
		if to, k := c.take().lines.To, c.log.Keep(); k.Why != nil || k.Lines < to {
			t.Fatalf("read up to line %d, and the file has %d: %v", to, k.Lines, k.Why)
		}
	}
	c.log.Drop()
}

// Read out of a saved output: it is not saved again, and the answer says why.
func TestNotSavedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		f := fs.next()
		f.say(rows(1, 3000))
		f.end(0)
		out, err := m.Run(t.Context(), Command{Line: "fake", Dir: "/", FromSaved: true}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if s := report(out); !strings.HasSuffix(s, "\n"+spill.NotAgain) {
			t.Errorf("%s", s[len(s)-300:])
		}
	})
}
