package session

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 73: where what a script says waits for the model.

func notice(text string) codexapi.Item {
	return codexapi.ScriptNotice(codexapi.Item{Type: "function_call", CallID: "a"}, 1, text)
}

func words(items []codexapi.Item) []string {
	var got []string
	for _, it := range items {
		if _, text, ok := it.Notice(); ok {
			got = append(got, text)
		} else if len(it.Content) > 0 {
			got = append(got, it.Content[0].Text)
		}
	}
	return got
}

// TestNotices: between turns they wait here, in a turn in its buffer, and
// one that comes as the turn has taken its last look is the next turn's. So
// is what the turn did not get to: what the user typed to it is not.
func TestNotices(t *testing.T) {
	var n notices
	check := func(what string, got []codexapi.Item, want ...string) {
		t.Helper()
		if !slices.Equal(words(got), want) {
			t.Errorf("%s: %q, want %q", what, words(got), want)
		}
	}
	n.put(notice("before"))
	p := newPendingInput()
	check("as the first turn starts", n.attach(p), "before")
	n.put(notice("in time"))
	check("the turn's next request", p.take(), "in time")
	if !p.finish() {
		t.Fatal("nothing waits, and the turn may not end")
	}
	n.put(notice("late")) // the turn has yet to report
	check("in the buffer of a turn that is over", p.take())
	check("what the user said to it", n.detach(p))
	n.put(notice("later"))

	p = newPendingInput()
	check("as the second starts", n.attach(p), "late", "later")
	n.put(notice("half"))
	p.put(codexapi.UserMessage("快点"))
	n.put(notice("all"))
	if p.finish() {
		t.Error("three wait, and the turn may end")
	}
	check("of a turn that failed, the user's", n.detach(p), "快点")
	check("and what is kept", n.take(), "half", "all")
	check("once", n.take())
	n.put(notice("after")) // p was never closed: nobody takes from it again all the same
	check("after a turn that failed", n.take(), "after")
}

// TestPutQuietly: what a script says wakes who waits for something to come,
// and does not cut the reply short; the user's words after it do.
func TestPutQuietly(t *testing.T) {
	p := newPendingInput()
	came := p.came()
	p.putQuietly(notice("half"))
	select {
	case <-came:
	default:
		t.Error("nobody is woken")
	}
	select {
	case <-p.arrived:
		t.Error("the reply is cut short for a script")
	default:
	}
	p.put(codexapi.UserMessage("快点"))
	select {
	case <-p.arrived:
	default:
		t.Error("the reply is not cut short for the user")
	}
	if got := words(p.take()); !slices.Equal(got, []string{"half", "快点"}) {
		t.Errorf("taken: %q", got)
	}
}

// TestNoticeWithoutItsCall: a turn that was left behind never recorded the
// call of exec. An output without its call is a 400, for the rest of the
// session: it stays out of the history.
func TestNoticeWithoutItsCall(t *testing.T) {
	s := &Session{events: newEventQueue(), history: history.History{}}
	s.cfg.Store(&Config{})
	other := codexapi.Item{Type: "function_call", CallID: "b", Name: "exec"}
	s.history.Record(other, codexapi.ToolOutput(other, "aborted"))
	s.recordNotices("1", []codexapi.Item{notice("half")})
	if got := s.history.ForPrompt(); len(got) != 2 {
		t.Errorf("recorded: %+v", got)
	}
	call := codexapi.Item{Type: "function_call", CallID: "a", Name: "exec"}
	s.history.Record(call, codexapi.ToolOutput(call, "aborted"))
	s.recordNotices("1", []codexapi.Item{notice("half")})
	if got := s.history.ForPrompt(); len(got) != 5 || s.events.len() != 1 {
		t.Errorf("recorded: %+v, %d events", got, s.events.len())
	}
}

// TestNoticeAfterSummary: the call of exec went when the conversation was made short,
// and the script goes on (Lesson 99). What it says comes by itself, once, and says
// which script it is; to the user it is said as before. An output of anything else
// that has no call is not taken, short or not.
func TestNoticeAfterSummary(t *testing.T) {
	for _, asMessages := range []bool{false, true} {
		s := &Session{events: newEventQueue(), history: history.History{}}
		s.cfg.Store(&Config{UntrustedAsMessages: asMessages})
		call := codexapi.Item{Type: "function_call", CallID: "b", Name: "exec"}
		s.history.Record(fragment.New(fragment.ConversationSummary, "## Task\n一"), call, codexapi.ToolOutput(call, "Script running with cell ID 2"))
		there := codexapi.ScriptNotice(call, 2, "two")
		s.recordNotices("1", []codexapi.Item{notice("half"), codexapi.ToolOutput(codexapi.Item{Type: "function_call", CallID: "c"}, "late"), there})
		got := s.history.ForPrompt()[3:]
		if len(got) != 2 || !reflect.DeepEqual(got[1], there) || s.events.len() != 2 {
			t.Fatalf("as messages %v: recorded %+v, %d events", asMessages, got, s.events.len())
		}
		first := got[0]
		if asMessages {
			if key, ok := fragment.HostKey(first); !ok || key != fragment.ScriptSays || first.Role != "user" || !strings.Contains(first.Content[0].Text, "cell ID 1. ") {
				t.Errorf("as a message: %+v", first)
			}
			continue
		}
		if cell, text, ok := first.Notice(); !first.IsContextOutput() || first.Name != fragment.ScriptSays || !ok || cell != 1 || text != "half" {
			t.Errorf("as an output: %+v", first)
		}
	}
}

// putting is a clock that has a script of the call id say something, as somebody looks
// at it in a turn that has begun: before its first request.
type putting struct {
	ticking
	notices *notices
	id      string
	done    bool
}

func (c *putting) Now() (time.Time, error) {
	if n := c.notices; n != nil && !c.done {
		n.mu.Lock()
		running := n.turn != nil
		n.mu.Unlock()
		if running {
			c.done = true
			n.put(codexapi.ScriptNotice(codexapi.Item{Type: "function_call", CallID: c.id}, 1, "half"))
		}
	}
	return c.ticking.Now()
}

// TestRefusedNotice: a script says something, the request that has it is too long for
// the server, and the conversation is made short. What came in for that request stays,
// but the call the script was started with is gone: with an output of it, every request
// from then on would be refused.
func TestRefusedNotice(t *testing.T) {
	srv := &strict{reply: asksFor(1)}
	clock := &putting{ticking: ticking{at: time.Date(2031, 5, 6, 7, 0, 0, 0, time.UTC)}}
	s, path := against(t, srv, 6_000, window(272_000, 0), func(c *Config) { c.Environment, c.Clock = &environment.Config{}, clock })
	hears(t, s, "查一个")
	hears(t, s, "再查一个")
	for _, it := range s.history.ForPrompt() {
		if it.IsToolOutput() {
			clock.id = it.CallID
		}
	}
	srv.limit, clock.notices = 12_000, &s.notices
	if done := ended(hears(t, s, "第三件")); done.Err != nil {
		t.Fatal(done.Err)
	}
	if !slices.ContainsFunc(srv.refused.Input, func(it codexapi.Item) bool { _, _, ok := it.Notice(); return ok && it.IsToolOutput() }) {
		t.Fatal("the request that was refused does not have what the script said")
	}
	items := s.history.ForPrompt()
	if err := modeltest.PairingError(items); err != nil {
		t.Error(err)
	}
	if got := words(slices.DeleteFunc(items, func(it codexapi.Item) bool { _, _, ok := it.Notice(); return !ok })); !slices.Equal(got, []string{"half"}) {
		t.Errorf("the script's words are there as %q", got)
	}
	if _, saved := fromFile(t, path); saved != now(t, s) {
		t.Error("the file has something else")
	}
}
