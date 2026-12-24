package clock

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// TestSystemSleep: it sleeps as long as it is told, to the nanosecond, over
// many steps or within one; and stops when it is told to.
func TestSystemSleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, d := range []time.Duration{time.Millisecond, step, 12*time.Hour + time.Millisecond} {
			start := time.Now()
			if err := (System{}).Sleep(t.Context(), d); err != nil {
				t.Fatal(err)
			}
			if got := time.Since(start); got != d {
				t.Errorf("Sleep(%s) took %s", d, got)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		start := time.Now()
		err := (System{}).Sleep(ctx, time.Hour)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 25*time.Second {
			t.Errorf("Sleep under a ctx of 25s: %v after %s", err, time.Since(start))
		}
	})
}

// TestSleepSuspended: the lid is closed a minute into a sleep of 30, for an
// hour: no timer runs meanwhile, only the clock on the wall goes on. The
// sleep is over within a step of the lid being opened, not 29 minutes on.
func TestSleepSuspended(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		now := func() time.Time {
			wall := time.Now().Round(0) // synctest's time stands for the monotonic clock
			if time.Since(start) > time.Minute {
				wall = wall.Add(time.Hour)
			}
			return wall
		}
		if err := sleep(t.Context(), 30*time.Minute, now); err != nil {
			t.Fatal(err)
		}
		if got := time.Since(start); got != time.Minute+step {
			t.Errorf("awake after %s of running, want %s", got, time.Minute+step)
		}
	})
}

// TestBetween: the reading that says more counts; a clock set back does not
// make a sleep longer, nor the time negative.
func TestBetween(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		time.Sleep(time.Minute)
		end := time.Now()
		for _, tt := range []struct {
			name       string
			start, end time.Time
			want       time.Duration
		}{
			{"both say a minute", start, end, time.Minute},
			{"only the wall is there", start.Round(0), end.Round(0), time.Minute},
			{"the wall was set back", start.Round(0), start.Round(0).Add(-time.Hour), 0},
		} {
			if got := Between(tt.start, tt.end); got != tt.want {
				t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
			}
		}
	})
}

func TestSay(t *testing.T) {
	east := time.FixedZone("", 5*3600+1800)
	if got, want := Say(time.Date(2027, 3, 2, 1, 4, 5, 999, east)), "It is 2027-03-01 19:34:05 UTC."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
