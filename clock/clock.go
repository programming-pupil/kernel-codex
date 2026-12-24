// Package clock tells kcodex what time it is, and waits. Lesson 68.
//
// A model knows neither: the time is in none of its tokens, and nothing in
// it waits. What it reads of the time, and how long it sleeps, comes from
// here, through one interface, so that whoever embeds kcodex can put a
// clock of their own in the system's place: a simulation in which a night
// goes by in a second, a test in which the clock breaks. Codex has the
// same seam, for the same reasons (TimeProvider, core/src/current_time.rs;
// the pull request that lets the host's clock drive clock.sleep, 30113,
// names simulated clocks).
package clock

import (
	"context"
	"time"
)

// Clock is a clock.
type Clock interface {
	// Now is the time. An error says the clock cannot be read: one that is
	// asked over a wire, say. The system's never fails.
	Now() (time.Time, error)
	// Sleep returns nil once d has gone by on this clock. It returns
	// sooner, with ctx's error, once ctx ends. Any other error says the
	// clock cannot tell when d is over.
	Sleep(ctx context.Context, d time.Duration) error
}

// System is the clock of the computer.
type System struct{}

// Now is time.Now.
func (System) Now() (time.Time, error) { return time.Now(), nil }

// Sleep waits until d has gone by, the time the computer was suspended
// for included.
//
// A timer alone does not count that: Go's run on the monotonic clock,
// which stands still while the lid is closed (mach_absolute_time on macOS,
// CLOCK_MONOTONIC on Linux). A sleep of 30 minutes with an hour of closed
// lid in it would end an hour and a half after it began, and nobody would
// wait that long on purpose. Codex's does: its timers run on a clock that
// stands still too. So this one sleeps a step at a time, and after each
// asks what time it is.
func (System) Sleep(ctx context.Context, d time.Duration) error {
	return sleep(ctx, d, time.Now)
}

// step is how long Sleep sleeps at a time: how late it may be, at most,
// once the computer wakes up. Looking 8,640 times a day costs nothing.
const step = 10 * time.Second

func sleep(ctx context.Context, d time.Duration, now func() time.Time) error {
	start := now()
	for {
		left := d - Between(start, now())
		if left <= 0 {
			return nil
		}
		t := time.NewTimer(min(left, step))
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
}

// Between is how long it was from start to end, both from one Clock. The
// system's times carry two readings, and Between takes the one that says
// more: the monotonic one misses the time the computer was suspended for;
// the one on the wall misses what it was set back by meanwhile. A clock
// set forward counts as time gone by: the two cannot be told apart.
func Between(start, end time.Time) time.Duration {
	return max(end.Sub(start), end.Round(0).Sub(start.Round(0)), 0)
}

// Layout is how the model reads a time: to the second, always UTC, for the
// clock knows nothing of where the user is. Codex's words.
const Layout = "It is 2006-01-02 15:04:05 UTC."

// Say is t, as the model reads it.
func Say(t time.Time) string { return t.UTC().Format(Layout) }
