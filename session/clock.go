package session

import (
	"time"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 68: the time, told without being asked for.
//
// The time changes, and what has been sent must not: the server's cache
// serves a request as far as it begins like one before. So the time is not
// kept in one place and changed there; it is said again, at the end, and
// the older ones stay. The model goes by the last.
//
// When it was last told is not kept anywhere: the history says. So a
// session resumed the next day is told on its first request, one that was
// rolled back to before a reminder is told again, and one forked a second
// ago is not. Codex keeps the time of the last one in memory, per session
// (core/src/session/time_reminder.rs).

// remind is the turn's engine.Config.Remind: what to tell the model before a
// request, the time, and what has changed while the turn runs:
// midnight goes by, and nobody types (Lesson 80); the user changes their rules
// (Lesson 81); a turn suspended goes on in a process that was given other
// instructions (Lesson 82); little more goes into the conversation (Lesson 106).
func (tc *turnContext) remind(m models.Info) func([]codexapi.Item) []codexapi.Item {
	c := &tc.cfg
	return func(items []codexapi.Item) []codexapi.Item {
		out := tc.catchUp(items)
		if c.TimeReminder > 0 {
			if it, ok := tellTime(items, c.clock(), c.TimeReminder); ok {
				out = append(out, it)
			}
		}
		if it, ok := tc.tellRemaining(m, items); ok {
			out = append(out, it)
		}
		return out
	}
}

// clock is what the session tells the time by.
func (c *Config) clock() clock.Clock {
	if c.Clock != nil {
		return c.Clock
	}
	return clock.System{}
}

// tellTime is what to tell the model of the time, after items; false:
// nothing. It is told the time if it never was, if it was every ago or
// longer, and if what it was told is still to come: the clock was set back,
// and the model would take the wrong one for the last. A clock that cannot
// be read is told once: until it can, the model knows that what it was told
// before is old.
func tellTime(items []codexapi.Item, by clock.Clock, every time.Duration) (codexapi.Item, bool) {
	last, unavailable := lastTold(items)
	now, err := by.Now()
	switch ago := now.Sub(last); {
	case err != nil && unavailable:
		return codexapi.Item{}, false
	case err != nil:
		return fragment.New(fragment.TimeUnavailable, fragment.NoTime), true
	case !last.IsZero() && ago >= 0 && ago < every:
		return codexapi.Item{}, false
	}
	return fragment.New(fragment.CurrentTime, clock.Say(now)), true
}

// lastTold is the time the model was last told; zero if it never was, or
// if the last it was told is that the time is unavailable. Only a
// developer message counts: the user may write what they like.
func lastTold(items []codexapi.Item) (at time.Time, unavailable bool) {
	for i := len(items) - 1; i >= 0; i-- {
		one := items[i : i+1]
		for range fragment.Said(one, fragment.TimeUnavailable) {
			return time.Time{}, true
		}
		for said := range fragment.Said(one, fragment.CurrentTime) {
			if at, err := time.Parse(clock.Layout, said); err == nil {
				return at, false
			}
		}
	}
	return time.Time{}, false
}
