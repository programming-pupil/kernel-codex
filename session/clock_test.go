package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 68: time, and what ends a wait for it.

// TestCame: the channel is closed as long as something waits, whoever asks
// and however many; taking it starts the next wait.
func TestCame(t *testing.T) {
	p := newPendingInput()
	closed := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}
	first, second := p.came(), p.came()
	if closed(first) {
		t.Fatal("something came, before anything did")
	}
	p.put(codexapi.UserMessage("一"))
	p.put(codexapi.UserMessage("二"))
	if !closed(first) || !closed(second) || !closed(p.came()) {
		t.Error("something came, and not everyone who waits knows")
	}
	if len(p.arrived) != 1 {
		t.Error("the engine's own signal is gone")
	}
	if n := len(p.take()); n != 2 || closed(p.came()) {
		t.Errorf("took %d; what was taken still wakes the next to wait", n)
	}
	if p.take(); closed(p.came()) {
		t.Error("nothing taken, and something came")
	}
	p.put(codexapi.UserMessage("三"))
	if !closed(p.came()) {
		t.Error("the next one wakes nobody")
	}
}

// TestUserShellWakes: a command the user types while the model sleeps ends
// the sleep once it is over: what it wrote is for the next request, as a
// word of theirs is. Codex's does too (inject_if_running notifies).
func TestUserShellWakes(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(func() codexapi.Item {
		it := modeltest.Call("c1", "sleep", `{"duration_ms":3600000}`)
		it.Namespace = "clock"
		return it
	}()), modeltest.Answer("好。"))
	c := config(m)
	reg := tools.MustRegistry(tools.Sleep())
	c.Engine.Tools, c.Engine.RunCall = reg.Specs(), reg.RunCall
	s := Start(t.Context(), c)
	turn, err := s.StartTurn(t.Context(), "等部署")
	if err != nil {
		t.Fatal(err)
	}
	for asleep := false; !asleep; {
		te, ok := next(t, s).Msg.(TurnEvent)
		if ok {
			_, asleep = te.Event.(engine.ToolStarted)
		}
	}
	shellBeside(t, s, "echo 部署好了")
	if res := complete(t, s, turn.TurnID); res.Err != nil {
		t.Fatal(res.Err)
	}
	in := m.Prompts()[1].Input
	i := slices.IndexFunc(in, func(it codexapi.Item) bool { return it.Type == "function_call_output" })
	if i < 0 || i != len(in)-2 || !strings.HasSuffix(in[i].Output, "Sleep interrupted by new input.") ||
		!strings.Contains(in[i+1].Content[0].Text, "部署好了") {
		t.Errorf("the model read %+v", in)
	}
}

type clockAt struct {
	time.Time
	err error
}

func (c clockAt) Now() (time.Time, error)                    { return c.Time, c.err }
func (c clockAt) Sleep(context.Context, time.Duration) error { return c.err }

// TestReminder: when the model is told the time, going by what the history
// says it was told.
func TestReminder(t *testing.T) {
	at := func(clock string) time.Time {
		v, err := time.Parse(time.DateTime, "2027-03-02 "+clock)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	told := func(clock string) codexapi.Item {
		return codexapi.DeveloperMessage("<current_time_reminder>It is 2027-03-02 " + clock + " UTC.</current_time_reminder>")
	}
	hi, unavailable := codexapi.UserMessage("在吗"), codexapi.DeveloperMessage(timeUnavailable)
	broken := errors.New("no answer")
	for _, tt := range []struct {
		name  string
		items []codexapi.Item
		now   clockAt
		want  string // the time told, "" for none, or timeUnavailable
	}{
		{"never told", []codexapi.Item{codexapi.DeveloperMessage("你是店员。"), hi}, clockAt{Time: at("22:10:05")}, "22:10:05"},
		{"told just now", []codexapi.Item{hi, told("22:10:05"), hi}, clockAt{Time: at("22:11:04")}, ""},
		{"told a minute ago", []codexapi.Item{hi, told("22:10:05"), hi}, clockAt{Time: at("22:11:05")}, "22:11:05"},
		{"the last one counts", []codexapi.Item{told("21:00:00"), told("22:10:05")}, clockAt{Time: at("22:10:06")}, ""},
		{"the clock was set back", []codexapi.Item{told("22:10:05")}, clockAt{Time: at("21:10:05")}, "21:10:05"},
		{"the user says it", []codexapi.Item{codexapi.UserMessage(told("22:10:05").Content[0].Text)}, clockAt{Time: at("22:10:06")}, "22:10:06"},
		{"the clock broke", []codexapi.Item{told("22:10:05")}, clockAt{err: broken}, timeUnavailable},
		{"it is still broken", []codexapi.Item{told("22:10:05"), unavailable, hi}, clockAt{err: broken}, ""},
		{"it works again", []codexapi.Item{told("22:10:05"), unavailable, hi}, clockAt{Time: at("22:10:06")}, "22:10:06"},
		{"it broke again", []codexapi.Item{unavailable, told("22:10:05")}, clockAt{err: broken}, timeUnavailable},
	} {
		want := tt.want
		if want != "" && want != timeUnavailable {
			want = told(want).Content[0].Text
		}
		if got := reminder(tt.items, tt.now, time.Minute); got != want {
			t.Errorf("%s: %q, want %q", tt.name, got, want)
		}
	}
}
