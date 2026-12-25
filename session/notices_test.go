package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/history"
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
