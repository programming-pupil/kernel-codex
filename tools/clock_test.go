package tools

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
)

// standing is a clock that stands at at; or, with err, one that is broken.
type standing struct {
	at  time.Time
	err error
}

func (c standing) Now() (time.Time, error)                    { return c.at, c.err }
func (c standing) Sleep(context.Context, time.Duration) error { return c.err }

// TestCurrTime: the time is the turn's clock's, in UTC; a clock that fails
// is told as that, and as a failure.
func TestCurrTime(t *testing.T) {
	reg := MustRegistry(CurrTime())
	if !reg.Parallel("clock.curr_time") {
		t.Error("two calls to look at the clock wait for each other")
	}
	call := codexapi.Item{Type: "function_call", CallID: "c1", Namespace: "clock", Name: "curr_time", Arguments: "{}"}
	at := time.Date(2027, 3, 2, 1, 4, 5, 0, time.FixedZone("", 3600))
	for _, tt := range []struct {
		name string
		c    clock.Clock
		want string
		ok   bool
	}{
		{"a clock", standing{at: at}, "It is 2027-03-02 00:04:05 UTC.", true},
		{"a broken one", standing{err: errors.New("no answer")}, "error: failed to read current time: no answer", false},
	} {
		got, ok := reg.RunCall(WithTurn(t.Context(), Turn{Clock: tt.c}), call)
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s: %q, %t, want %q, %t", tt.name, got, ok, tt.want, tt.ok)
		}
	}
	// With none, the system's: now, give or take.
	got, _ := reg.RunCall(t.Context(), call)
	at, err := time.Parse(clock.Layout, got)
	if err != nil || time.Since(at) > time.Minute || time.Since(at) < -time.Minute {
		t.Errorf("without a clock: %q, %v", got, err)
	}
}

// TestWithoutClock: what is taken out is kcodex's own, not whatever has the
// name; and the caller's tools are not changed.
func TestWithoutClock(t *testing.T) {
	theirs := New(codexapi.Tool{Type: "function", Name: "alarm", Description: "Set an alarm."},
		func(context.Context, struct{}) (string, error) { return "", nil })
	namesake := New(codexapi.Tool{Type: "function", Name: "curr_time", Description: "The time at our plant."},
		func(context.Context, struct{}) (string, error) { return "", nil })
	both := MustRegistry(append([]Tool{CurrTime(), Sleep(), UpdatePlan()}, Namespaced("clock", "", theirs)...)...).Specs()
	for _, tt := range []struct {
		name string
		ts   []codexapi.Tool
		want []string
	}{
		{"only kcodex's", MustRegistry(CurrTime(), Sleep(), UpdatePlan()).Specs(), []string{"update_plan"}},
		{"beside another's", both, []string{"clock.alarm", "update_plan"}},
		{"another's of the same name", MustRegistry(Namespaced("clock", "", namesake)...).Specs(), []string{"clock.curr_time"}},
	} {
		var got []string
		for _, s := range WithoutClock(tt.ts) {
			got = append(got, s.QualifiedNames()...)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
	if got := both[0].QualifiedNames(); !slices.Equal(got, []string{"clock.curr_time", "clock.sleep", "clock.alarm"}) {
		t.Errorf("the caller's namespace holds %q now", got)
	}
}

func sleepCall(ms string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: "c1", Namespace: "clock", Name: "sleep", Arguments: `{"duration_ms":` + ms + `}`}
}

// inbox is Turn.Came of a turn that something comes in for d after it is
// asked; d below 0: never.
func inbox(d time.Duration) func() <-chan struct{} {
	return func() <-chan struct{} {
		came := make(chan struct{})
		if d == 0 {
			close(came)
		} else if d > 0 {
			time.AfterFunc(d, func() { close(came) })
		}
		return came
	}
}

// TestSleep: it sleeps to the end, or until something comes in, and says
// which, and how long it was. As the two come at the same moment, the time
// was up, whichever the select saw first: hence the many rounds.
func TestSleep(t *testing.T) {
	reg := MustRegistry(Sleep())
	if reg.Parallel("clock.sleep") {
		t.Error("a call after a sleep does not wait for it")
	}
	synctest.Test(t, func(t *testing.T) {
		for range 50 {
			for _, tt := range []struct {
				name string
				came func() <-chan struct{}
				want string
			}{
				{"nothing comes", inbox(-1), "Wall time: 300.0000 seconds\nSleep completed."},
				{"no turn to hear of anything", nil, "Wall time: 300.0000 seconds\nSleep completed."},
				{"something comes", inbox(123*time.Second + 400*time.Millisecond), "Wall time: 123.4000 seconds\nSleep interrupted by new input."},
				{"it is there already", inbox(0), "Wall time: 0.0000 seconds\nSleep interrupted by new input."},
				{"it comes as the time is up", inbox(5 * time.Minute), "Wall time: 300.0000 seconds\nSleep completed."},
			} {
				got, ok := reg.RunCall(WithTurn(t.Context(), Turn{Came: tt.came}), sleepCall("300000"))
				if got != tt.want || !ok {
					t.Fatalf("%s: %q, %t, want %q", tt.name, got, ok, tt.want)
				}
			}
		}
	})
}

// TestSleepBounds: from 1 ms to 12 hours; the model reads what it may ask.
func TestSleepBounds(t *testing.T) {
	reg := MustRegistry(Sleep())
	synctest.Test(t, func(t *testing.T) {
		for ms, want := range map[string]string{
			"0": "error: duration_ms must be between 1 and 43200000", "-5": "error: duration_ms must be between 1 and 43200000",
			"43200001": "error: duration_ms must be between 1 and 43200000", "1.5": "error: arguments are not valid JSON",
			"1": "Wall time: 0.0010 seconds\n", "43200000": "Wall time: 43200.0000 seconds\n",
		} {
			if got, _ := reg.RunCall(t.Context(), sleepCall(ms)); !strings.HasPrefix(got, want) {
				t.Errorf("%s: %q, want %q", ms, got, want)
			}
		}
	})
}

// plays is a clock on which time goes by at once, as in a simulation: Sleep
// moves it on. It hears of no ctx if deaf.
type plays struct {
	at   time.Time
	deaf bool
	err  error
}

func (c *plays) Now() (time.Time, error) { return c.at, nil }
func (c *plays) Sleep(_ context.Context, d time.Duration) error {
	if c.deaf {
		select {}
	}
	c.at = c.at.Add(d)
	return c.err
}

// holds is a clock that sleeps until it is let go of, and says both.
type holds struct {
	clock.System
	asleep, let chan struct{}
}

func (h *holds) Sleep(ctx context.Context, _ time.Duration) error {
	close(h.asleep)
	<-ctx.Done()
	close(h.let)
	return ctx.Err()
}

// TestSleepOnAnotherClock: the time slept is that clock's; it does not run
// when there is nothing to wait for, and is let go of when something comes;
// when it fails, the model is told; and one that does not hear of the turn being stopped does not hold it up.
func TestSleepOnAnotherClock(t *testing.T) {
	reg := MustRegistry(Sleep())
	c := &plays{at: time.Date(2027, 3, 2, 22, 0, 0, 0, time.UTC)}
	turn := Turn{Clock: c}
	if got, _ := reg.RunCall(WithTurn(t.Context(), turn), sleepCall("28800000")); got != "Wall time: 28800.0000 seconds\nSleep completed." || c.at.Hour() != 6 {
		t.Errorf("%q, and it is %s", got, c.at)
	}
	turn.Came = inbox(0)
	if got, _ := reg.RunCall(WithTurn(t.Context(), turn), sleepCall("28800000")); got != "Wall time: 0.0000 seconds\nSleep interrupted by new input." || c.at.Hour() != 6 {
		t.Errorf("something was there already: %q, and it is %s", got, c.at)
	}
	turn.Came, c.err = nil, errors.New("the wire is cut")
	if got, ok := reg.RunCall(WithTurn(t.Context(), turn), sleepCall("1000")); got != "error: failed to read current time: the wire is cut" || ok {
		t.Errorf("a clock that fails: %q, %t", got, ok)
	}
	held := &holds{asleep: make(chan struct{}), let: make(chan struct{})}
	turn = Turn{Clock: held, Came: func() <-chan struct{} { return held.asleep }} // not before: then it would not run
	reg.RunCall(WithTurn(t.Context(), turn), sleepCall("1000"))
	select {
	case <-held.let:
	case <-time.After(5 * time.Second):
		t.Error("something came, and the clock still sleeps")
	}
	turn.Came = nil
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(time.Millisecond, cancel)
	turn.Clock = &plays{deaf: true}
	if got, ok := reg.RunCall(WithTurn(ctx, turn), sleepCall("1000")); ok {
		t.Errorf("stopped: %q", got)
	}
}
