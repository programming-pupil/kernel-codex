package tools

import (
	"context"
	"errors"
	"slices"
	"testing"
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
	both := MustRegistry(append(Namespaced("clock", "", theirs), CurrTime(), UpdatePlan())...).Specs()
	for _, tt := range []struct {
		name string
		ts   []codexapi.Tool
		want []string
	}{
		{"only kcodex's", MustRegistry(CurrTime(), UpdatePlan()).Specs(), []string{"update_plan"}},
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
	if n := len(both[0].Tools); n != 2 {
		t.Errorf("the caller's namespace has %d tools now, want its 2", n)
	}
}
