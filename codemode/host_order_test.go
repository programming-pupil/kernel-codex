package codemode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Lesson 74: two things at once, and either may be first. Each pair is held
// at the point where it matters, and tried both ways.

const readyLine = `{"type":"ready","protocol":1}` + "\n"

// saying is a host that says ready, waits for its script, says lines, and is
// gone.
func saying(lines ...string) *Host {
	return talkingTo(func(in io.Reader, out io.Writer) {
		_, _ = io.WriteString(out, readyLine)
		if _, err := newListener(in).next(); err != nil {
			return
		}
		go func() { _, _ = io.Copy(io.Discard, in) }()
		for _, l := range lines {
			if _, err := io.WriteString(out, l+"\n"); err != nil {
				return
			}
		}
	})
}

// TestDiesAsItSaysSomething: what a process has said counts, though it died
// right after; what it has not, does not.
func TestDiesAsItSaysSomething(t *testing.T) {
	const died = "the process of the script died: it just ended. No other script is affected, and what was stored is still there"
	const put, end = `{"type":"put","key":"n","text":"1"}`, `{"type":"end","unseen":["oops"]}`
	for name, tc := range map[string]struct {
		says []string
		want string // shown, said, stored, unseen, calls, error
	}{
		"the end":                 {[]string{`{"type":"show","text":"all"}`, end}, "all [] [] [oops] [] <nil>"},
		"the end, and nonsense":   {[]string{end, "fatal error: oops"}, " [] [] [oops] [] <nil>"},
		"something to store":      {[]string{put}, ` [] ["n" (1 B)] [] [] ` + died},
		"half of it":              {[]string{put[:20]}, ` [] [] [] [] the process of the script sent a line that is no message: "{\"type\":\"put\",\"key\":\n", and was ended`},
		"something to say":        {[]string{`{"type":"notify","text":"hey"}`}, " [hey] [] [] [] " + died},
		"a call":                  {[]string{`{"type":"call","text":"{}"}`}, " [] [] [] [{work false true false done}] " + died},
		"the end, after the call": {[]string{`{"type":"call","text":"{}"}`, end}, " [] [] [oops] [{work false true false done}] <nil>"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var said []string
				work := Tool{Name: "work", Call: func(ctx context.Context, _ string) func() Reply {
					return func() Reply { time.Sleep(time.Minute); return Reply{Text: "done"} }
				}}
				host, taken := saying(tc.says...), make(chan struct{})
				late := &Host{start: func() (*process, error) { <-taken; return host.open() }}
				c := Start(t.Context(), Script{Host: late, Source: "x", Tools: []Tool{work}, Notify: func(s string) { said = append(said, s) }})
				c.Take()     // nobody waits: what it says with notify goes out
				close(taken) // and only now does it say anything, or that is lost here
				<-c.Over()
				out, _ := c.Take()
				if got := fmt.Sprintf("%s %v %v %v %v %v", shownBy(out), said, out.Stored, out.Unseen, out.Calls, out.Err); got != tc.want {
					t.Errorf("got  %s\nwant %s", got, tc.want)
				}
				<-c.Gone()
			})
		})
	}
}

// TestStoppedAsItBegins: stopped while its process is being started, or
// before it has said that it is there. Whoever waits hears at once, and once
// there is a process, it is ended.
func TestStoppedAsItBegins(t *testing.T) {
	enough := errors.New("enough")
	for _, held := range []string{"starting", "not ready"} {
		t.Run(held, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				heard := make(chan string, 1)
				h := talkingTo(func(in io.Reader, out io.Writer) {
					if held == "not ready" {
						<-hold
					}
					_, _ = io.WriteString(out, readyLine)
					m, _ := newListener(in).next()
					heard <- m.Type
				})
				if open := h.start; held == "starting" {
					h.start = func() (*process, error) { <-hold; return open() }
				}
				c := Start(t.Context(), Script{Host: h, Source: "x"})
				synctest.Wait()
				c.Stop(enough)
				synctest.Wait()
				if !isClosed(c.Over()) || isClosed(c.Gone()) {
					t.Errorf("over %v, gone %v", isClosed(c.Over()), isClosed(c.Gone()))
				}
				close(hold)
				<-c.Gone()
				if out, _ := c.Take(); !errors.Is(out.Err, enough) {
					t.Error(out.Err)
				}
				if m := <-heard; m != "" {
					t.Errorf("it was sent %q", m)
				}
			})
		})
	}
}

// TestStoppedAsItEnds: the script gets to its end, and is stopped. If the
// end was here first, that is what it came to; else it was stopped, and
// what it says then goes nowhere.
func TestStoppedAsItEnds(t *testing.T) {
	enough := errors.New("enough")
	for _, first := range []string{"end", "stop"} {
		t.Run(first, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hold := make(chan struct{})
				h := talkingTo(func(in io.Reader, out io.Writer) {
					_, _ = io.WriteString(out, readyLine)
					go func() { _, _ = io.Copy(io.Discard, in) }()
					<-hold
					_, _ = io.WriteString(out, `{"type":"put","key":"n","text":"1"}`+"\n"+`{"type":"end"}`+"\n")
				})
				c := Start(t.Context(), Script{Host: h, Source: "x"})
				synctest.Wait()
				if first == "end" {
					close(hold)
					synctest.Wait()
					c.Stop(enough)
				} else {
					c.Stop(enough)
					synctest.Wait()
					close(hold)
				}
				<-c.Gone()
				out, over := c.Take()
				if want := first == "stop"; !over || errors.Is(out.Err, enough) != want || (len(out.Stored) == 0) != want {
					t.Errorf("%v, stored %v", out.Err, out.Stored)
				}
			})
		})
	}
}

// TestStoppedAsAReplyComes: a call ends because the script was stopped. The
// script does not hear of it: it would catch the error, and go on.
func TestStoppedAsAReplyComes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var lines []string
		h := talkingTo(func(in io.Reader, out io.Writer) {
			_, _ = io.WriteString(out, readyLine+`{"type":"call","text":"{}"}`+"\n")
			for from := newListener(in); ; {
				m, err := from.next()
				if err != nil {
					return
				}
				lines = append(lines, m.Type)
			}
		})
		// Its reply is there before anybody has ended the process.
		slow := Tool{Name: "slow", Call: func(ctx context.Context, _ string) func() Reply {
			return func() Reply { <-ctx.Done(); return Reply{Text: "stopped", Failed: true} }
		}}
		open := h.start
		h.start = func() (*process, error) {
			p, err := open()
			kill := p.kill
			p.kill = func() { time.Sleep(time.Second); kill() }
			return p, err
		}
		c := Start(t.Context(), Script{Host: h, Source: "x", Tools: []Tool{slow}})
		synctest.Wait()
		c.Stop(context.Canceled)
		<-c.Gone()
		if out, _ := c.Take(); !slices.Equal(lines, []string{msgRun}) || len(out.Calls) != 1 || out.Calls[0].Text != "stopped" {
			t.Errorf("it was sent %s; %+v", strings.Join(lines, " "), out.Calls)
		}
	})
}

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
