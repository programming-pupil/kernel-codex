package unifiedexec

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/wash"
)

// menu is what a program draws that has the user choose: item n of three.
func menu(n int) string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2JWhich till?")
	for i, name := range []string{"north door", "south door", "cellar"} {
		look := ""
		if i == n {
			look = "\x1b[7m"
		}
		fmt.Fprintf(&b, "\x1b[%d;3H%s %-12s\x1b[m", i+3, look, name)
	}
	return b.String()
}

// onScreen queues a fake on a terminal whose screen is kept, and washed if so.
func (fs *fakeStarts) onScreen(washed bool, typed func(f *fake, s string)) *fake {
	f := fs.next()
	f.pending = newKept(washed)
	f.pending.onScreen()
	f.typeIn = func(_ context.Context, s string, _ time.Time) error { // no echo: these programs turn it off
		typed(f, s)
		return nil
	}
	f.hangUp = func() {}
	f.reply = func([]byte) {}
	return f
}

func body(t *testing.T, out Output) string {
	t.Helper()
	s := report(out)
	_, b, ok := strings.Cut(s, "Output:\n")
	if !ok {
		t.Fatalf("no output in %q", s)
	}
	return b
}

// TestScreenOfAMenu: what comes before the menu is there, then the menu as it is at the
// end of each call, and what comes after it; a script gets what was written.
func TestScreenOfAMenu(t *testing.T) {
	for _, washed := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			m, fs := fakeManager(t)
			m.startTTY = m.start
			at := 0
			f := fs.onScreen(washed, func(f *fake, s string) {
				time.Sleep(time.Millisecond)
				switch s {
				case "\x1b[B":
					at++
					f.say(menu(at))
				case "\r":
					f.say("\x1b[?25h\x1b[?1049l" + "till: south door\r\n")
					f.end(0)
				}
			})
			go f.say("till setup\r\n\x1b[?1049h\x1b[?25l" + menu(0))
			out, err := m.ExecTTY(t.Context(), "setup", "/w", minYield)
			if err != nil {
				t.Fatal(err)
			}
			const top = "[kcodex: this program fills the screen, 24 rows of 80 columns. What is on it now"
			const marks = "\n[kcodex: What is between ⟦ and ⟧ is highlighted.]"
			page := func(items ...string) string { return "Which till?\n\n  " + strings.Join(items, "\n  ") }
			if got, want := body(t, out), "till setup\r\n\n"+top+":]\n"+page("⟦north door⟧", " south door", " cellar")+marks; got != want {
				t.Errorf("washed %v: the model reads %q\nwant %q", washed, got, want)
			}
			_, drawn, _ := strings.Cut(body(t, out), "\r\n\n") // how much it was: what is on the screen counts
			if got, want := report(out), fmt.Sprintf("Original token count: %d\n", excerpt.Tokens("till setup\r\n")+excerpt.Tokens(drawn)); !strings.Contains(got, want) {
				t.Errorf("washed %v: the model reads %q, want %q in it", washed, got, want)
			}
			if d := out.Data(nil).Output; !strings.HasPrefix(d, "till setup\r\n\x1b[?1049h") || !strings.HasSuffix(d, "\x1b[m") {
				t.Errorf("a script gets %q", d)
			}
			for _, c := range []struct{ keys, want string }{
				{"", top + ", the same as before this call:]\n" + page("⟦north door⟧", " south door", " cellar") + marks},
				{"x", top + ", the same as before this call:]\n" + page("⟦north door⟧", " south door", " cellar") + marks},
				{"\x1b[B", top + ":]\n" + page(" north door", "⟦south door⟧", " cellar") + marks},
				{"\r", "till: south door\r\n"},
			} {
				if out, err = m.Write(t.Context(), 1000, c.keys, minYield); err != nil {
					t.Fatal(err)
				}
				if got := body(t, out); got != c.want {
					t.Errorf("washed %v, %q: the model reads %q\nwant %q", washed, c.keys, got, c.want)
				}
			}
			if out.ExitCode != 0 || out.SessionID != 0 {
				t.Errorf("got %+v", out)
			}
		})
	}
}

// TestScreenCursorMoves: a key that moves nothing but the cursor has changed the screen; one
// that brings it back where it was has not.
func TestScreenCursorMoves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		m.startTTY = m.start
		f := fs.onScreen(true, func(f *fake, s string) { f.say(s) })
		go f.say("\x1b[?1049h\x1b[Hcoffee 560\r\ntea 420\x1b[1;8H")
		out, err := m.ExecTTY(t.Context(), "jot", "/w", minYield)
		if err != nil {
			t.Fatal(err)
		}
		const page = ":]\ncoffee 560\ntea 420\n[kcodex: The cursor is in row "
		if got := body(t, out); !strings.HasSuffix(got, "now"+page+`1, after "coffee ", before "560".]`) {
			t.Errorf("the model reads %q", got)
		}
		for _, c := range []struct{ keys, want string }{
			{"\x1b[C", "now" + page + `1, after "coffee 5", before "60".]`},
			{"\x1b[B", "now" + page + `2, after "tea 420 ", at the end.]`},
			{"\x1b[A\x1b[D\x1b[C", "now" + page + `1, after "coffee 5", before "60".]`},
			{"\x1b[D\x1b[C", "now, the same as before this call" + page + `1, after "coffee 5", before "60".]`},
		} {
			if out, err = m.Write(t.Context(), 1000, c.keys, minYield); err != nil {
				t.Fatal(err)
			}
			if got := body(t, out); !strings.HasSuffix(got, c.want) {
				t.Errorf("%q: the model reads %q, want it to end with %q", c.keys, got, c.want)
			}
		}
	})
}

// TestScreenNotes: what is said of a screen, and where it goes among the rest.
func TestScreenNotes(t *testing.T) {
	const open = "[kcodex: this program fills the screen, 24 rows of 80 columns. What is on it now"
	for _, c := range []struct{ name, writes, want string }{
		{"nothing on it", "\x1b[?1049h", open + ": nothing]"},
		{"an editor", "\x1b[?1049h\x1b[Hcoffee 560\r\ntea 340\x1b[1;8H", open + ":]\ncoffee 560\ntea 340\n[kcodex: The cursor is in row 1, after \"coffee \", before \"560\".]"},
		{"at the end of a row", "\x1b[?1049h\x1b[2;1HName: ", open + ":]\n\nName:\n[kcodex: The cursor is in row 2, after \"Name: \", at the end.]"},
		{"at the start of one", "\x1b[?1049hyes\r", open + ":]\nyes\n[kcodex: The cursor is in row 1, before \"yes\".]"},
		{"in an empty one", "\x1b[?1049hyes\r\n", open + ":]\nyes\n[kcodex: The cursor is in row 2, which is empty.]"},
		{"with something chosen", "\x1b[?1049hYes \x1b[7mNo\x1b[m\r", open + ":]\nYes⟦No⟧\n[kcodex: What is between ⟦ and ⟧ is highlighted. The cursor is in row 1, before \"Yes No\".]"},
		{"with a question on top of it", "\x1b[?1049h\x1b[?25l\x1b[2;1H\x1b[7mtwo\x1b[m\x1b[1;9H\x1b[7mNo\x1b[m Yes", open + ":]\n       ⟦No⟧Yes\n⟦two⟧\n[kcodex: What is between ⟦ and ⟧ is highlighted; \"No\" was highlighted last.]"},
		{"after output in color", "\x1b[31mred\x1b[m\r\n\x1b[?1049h\x1b[Hyes\x1b[?25l", "red\r\n\n" + wash.InColor + "\n\n" + open + ":]\nyes"},
		{"its colors are no output", "\x1b[?1049h\x1b[31myes\x1b[?25l", open + ":]\nyes"},
		{"it left", "a\r\n\x1b[?1049h\x1b[31myes\x1b[?1049lb\r\n", "a\r\nb\r\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, fs := fakeManager(t)
				m.startTTY = m.start
				f := fs.onScreen(true, nil)
				go f.say(c.writes)
				out, err := m.ExecTTY(t.Context(), "fake", "/w", minYield)
				if got := body(t, out); err != nil || got != c.want {
					t.Errorf("%v: the model reads %q\nwant %q", err, got, c.want)
				}
			})
		})
	}
}

// TestScreenAtTheEnd: a program that ends without giving the screen back is no reason
// not to say what was on it.
func TestScreenAtTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		m.startTTY = m.start
		f := fs.onScreen(true, nil)
		go func() { f.say("\x1b[?1049hno such till"); f.end(2) }()
		out, err := m.ExecTTY(t.Context(), "fake", "/w", minYield)
		if got := body(t, out); err != nil || out.ExitCode != 2 || got != "[kcodex: this program filled the screen when it ended. What was on it:]\nno such till" {
			t.Errorf("%v, %+v: %q", err, out, got)
		}
	})
}

// TestScreenIsNotCut: the screen is there whole, however little the model asks for and
// however much there is before it; and all of it together is no more than the history
// takes without cutting it.
func TestScreenIsNotCut(t *testing.T) {
	full := "\x1b[?1049h\x1b[?25l\x1b[H" + strings.Repeat("一二三四五六七八九十", 4*24)
	long := strings.Repeat("a line of output, and it goes on and on\r\n", 3000)
	for _, c := range []struct {
		writes string
		asks   int
		policy int64
		whole  bool
	}{
		{full, 10, 10_000, true},
		{full, 0, 10_000, true},
		{long + full, 10_000, 10_000, true},
		{long + full, 20, 10_000, true},
		{long + full, 1 << 30, 3_000, true},
		{full, 1 << 30, 500, false}, // the user has the model keep next to nothing
		{long + "\x1b[?1049h" + strings.Repeat("a"+strings.Repeat("\u0301", 16), 1900), 1 << 30, 10_000, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			m, fs := fakeManager(t)
			m.startTTY = m.start
			f := fs.onScreen(false, nil)
			go f.say(c.writes)
			out, err := m.ExecTTY(t.Context(), "fake", "/w", minYield)
			if err != nil {
				t.Fatal(err)
			}
			policy := excerpt.InTokens(c.policy)
			s, _ := out.Read(c.asks, policy)
			if whole := strings.Count(s, "一二三四五六七八九十") == 4*24; whole != c.whole {
				t.Errorf("asked for %d of %d: whole %v\n%.300s", c.asks, c.policy, whole, s)
			}
			if !excerpt.Fits(s, excerpt.Gate(policy)) {
				t.Errorf("asked for %d of %d: %d tokens, the history will cut it", c.asks, c.policy, excerpt.Tokens(s))
			}
			if strings.HasPrefix(c.writes, long) && c.asks > 100 && !strings.Contains(s, "a line of output") {
				t.Errorf("asked for %d of %d: nothing left of the output\n%.300s", c.asks, c.policy, s)
			}
		})
	}
}

// TestScreenReadOnTheWay: however often somebody reads it on the way, what is written
// outside the full screen is in what they read, all of it, once, in order.
func TestScreenReadOnTheWay(t *testing.T) {
	r := rand.New(rand.NewPCG(2, 94))
	for range 300 {
		var in, plain strings.Builder
		for i := range 30 {
			switch r.IntN(4) {
			case 0:
				fmt.Fprintf(&in, "\x1b[?1049h\x1b[2;3H\x1b[7mdrawn %d\x1b[m\r\n\x1b[?25l\x1b[?1049l", i)
			case 1:
				in.WriteString("\x1b[?2026h\x1b[?2026l")
				plain.WriteString("\x1b[?2026h\x1b[?2026l")
			default:
				fmt.Fprintf(&in, "line %d 好\r\n", i)
				fmt.Fprintf(&plain, "line %d 好\r\n", i)
			}
		}
		k := newKept(false)
		k.onScreen()
		var got strings.Builder
		for rest := in.String(); rest != ""; {
			n := min(1+r.IntN(40), len(rest))
			_, _ = io.WriteString(k, rest[:n])
			if rest = rest[n:]; r.IntN(3) == 0 {
				p := k.take(rest == "")
				got.Write(p.head)
				got.Write(p.tail)
			}
		}
		p := k.take(true)
		got.Write(p.head)
		got.Write(p.tail)
		if got.String() != plain.String() {
			t.Fatalf("%q\nread as %q\nwant    %q", in.String(), got.String(), plain.String())
		}
	}
}

// TestScreenAnswersAreNobodyElses: what the terminal answers goes to the command alone, and
// the keys as it asked for them.
func TestScreenAnswersAreNobodyElses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		m.startTTY = m.start
		var typed, told []string
		f := fs.onScreen(true, func(f *fake, s string) { typed = append(typed, s) })
		f.reply = func(a []byte) { told = append(told, string(a)) }
		go func() {
			f.say("x\x1b[6n")
			f.say("\x1b[?1049h\x1b[?1h\x1b[2;1H\x1b[6")
			f.say("n")
		}()
		out, err := m.ExecTTY(t.Context(), "fake", "/w", minYield)
		if err != nil || !slices.Equal(told, []string{"\x1b[1;2R", "\x1b[2;1R"}) || strings.Contains(body(t, out)+out.Data(nil).Output, "R") {
			t.Errorf("%v: told %q; %q", err, told, body(t, out))
		}
		for _, keys := range []string{"\x1b[A", "abc\r"} {
			if _, err = m.Write(t.Context(), 1000, keys, 0); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(typed, []string{"\x1bOA", "abc\r"}) {
			t.Errorf("typed %q", typed)
		}
	})
}

// TestScreenIsWaitedFor: a call that ends while the program draws waits for it to be done,
// if that is soon.
func TestScreenIsWaitedFor(t *testing.T) {
	const ms = time.Millisecond
	type draw struct {
		at   time.Duration
		what string
	}
	for _, c := range []struct {
		name  string
		draws []draw
		wall  time.Duration
		want  string // on the screen
	}{
		{"drawn long ago", []draw{{10 * ms, "\x1b[?1049hall"}}, 250 * ms, "all"},
		{"drawn just now", []draw{{10 * ms, "\x1b[?1049h"}, {240 * ms, "all"}}, 290 * ms, "all"},
		{"in the middle of it", []draw{{230 * ms, "\x1b[?1049ha"}, {260 * ms, "l"}, {300 * ms, "l"}}, 350 * ms, "all"},
		{"no more of it for a while", []draw{{200 * ms, "\x1b[?1049hal"}, {260 * ms, "l"}}, 250 * ms, "al"},
		{"it says that it draws", []draw{{10 * ms, "\x1b[?1049h\x1b[?2026ha"}, {520 * ms, "ll\x1b[?2026l"}}, 570 * ms, "all"},
		{"and never that it is done", []draw{{10 * ms, "\x1b[?1049h\x1b[?2026hall"}}, 750 * ms, "all"},
		{"it left meanwhile", []draw{{240 * ms, "\x1b[?1049hall"}, {260 * ms, "\x1b[?1049lbye"}}, 290 * ms, ""},
		{"no program fills the screen", []draw{{240 * ms, "all"}, {260 * ms, "more"}}, 250 * ms, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, fs := fakeManager(t)
				m.startTTY = m.start
				fs.onScreen(true, func(f *fake, _ string) {
					go func() {
						begin := time.Now()
						for _, d := range c.draws {
							time.Sleep(time.Until(begin.Add(d.at)))
							f.say(d.what)
						}
					}()
				})
				if _, err := m.ExecTTY(t.Context(), "fake", "/w", 0); err != nil {
					t.Fatal(err)
				}
				out, err := m.Write(t.Context(), 1000, "x", 0)
				if err != nil || out.Wall != c.wall {
					t.Errorf("%v: it took %v, want %v", err, out.Wall, c.wall)
				}
				got := ""
				if out.screen != nil {
					got = strings.Join(out.screen.Lines, "|")
				}
				if got != c.want {
					t.Errorf("on the screen: %q, want %q", got, c.want)
				}
			})
		})
	}
}

// TestScreenNeverDone: one that draws all the time is looked at in time, and the turn can
// be stopped while a call waits for it; one that ends is not waited for.
func TestScreenNeverDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, fs := fakeManager(t)
		m.startTTY = m.start
		f := fs.onScreen(true, func(f *fake, s string) {
			if s == "q" {
				time.AfterFunc(305*time.Millisecond, func() { f.say("\x1b[?1049lbye"); f.end(0) })
			}
		})
		drawn := make(chan struct{})
		go func() {
			defer close(drawn)
			f.say("\x1b[?1049h")
			for i := 0; !f.hasExited(); i++ {
				f.say(fmt.Sprintf("\r%d", i))
				time.Sleep(10 * time.Millisecond)
			}
		}()
		out, err := m.ExecTTY(t.Context(), "fake", "/w", 0)
		if err != nil || out.Wall != minYield+drawingWait || out.screen == nil {
			t.Errorf("%v: %+v", err, out)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		if out, err = m.Write(ctx, 1000, "x", 0); err == nil || out.Wall != 300*time.Millisecond || out.SessionID != 1000 {
			t.Errorf("stopped: %v, %+v", err, out)
		}
		out, err = m.Write(t.Context(), 1000, "q", 0)
		if err != nil || out.Wall != 305*time.Millisecond || out.SessionID != 0 || body(t, out) != "bye" {
			t.Errorf("it ended: %v, %+v, %q", err, out, body(t, out))
		}
		<-drawn
	})
}
