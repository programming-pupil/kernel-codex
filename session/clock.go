package session

import (
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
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

// The messages are Codex's (core/src/context/current_time_reminder.rs).
const (
	timeOpen, timeClose = "<current_time_reminder>", "</current_time_reminder>"
	timeUnavailable     = "<current_time_unavailable>failed to read current time</current_time_unavailable>"
)

// remind is the turn's engine.Config.Remind; nil if the model is not to be
// told.
func (c *Config) remind() func([]codexapi.Item) []codexapi.Item {
	if c.TimeReminder <= 0 {
		return nil
	}
	var by clock.Clock = clock.System{}
	if c.Clock != nil {
		by = c.Clock
	}
	return func(items []codexapi.Item) []codexapi.Item {
		text := reminder(items, by, c.TimeReminder)
		if text == "" {
			return nil
		}
		return []codexapi.Item{codexapi.DeveloperMessage(text)}
	}
}

// reminder is what to tell the model of the time, after items; "": nothing.
// It is told the time if it never was, if it was every ago or longer, and
// if what it was told is still to come: the clock was set back, and the
// model would take the wrong one for the last. A clock that cannot be read
// is told once: until it can, the model knows that what it was told before
// is old.
func reminder(items []codexapi.Item, by clock.Clock, every time.Duration) string {
	last, unavailable := lastTold(items)
	now, err := by.Now()
	switch ago := now.Sub(last); {
	case err != nil && unavailable:
		return ""
	case err != nil:
		return timeUnavailable
	case !last.IsZero() && ago >= 0 && ago < every:
		return ""
	}
	return timeOpen + clock.Say(now) + timeClose
}

// lastTold is the time the model was last told; zero if it never was, or
// if the last it was told is that the time is unavailable. Only a
// developer message counts: the user may write what they like.
func lastTold(items []codexapi.Item) (at time.Time, unavailable bool) {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Type != "message" || it.Role != "developer" || len(it.Content) != 1 {
			continue
		}
		text := it.Content[0].Text
		if text == timeUnavailable {
			return time.Time{}, true
		}
		if s, ok := strings.CutPrefix(text, timeOpen); ok {
			if at, err := time.Parse(clock.Layout, strings.TrimSuffix(s, timeClose)); err == nil {
				return at, false
			}
		}
	}
	return time.Time{}, false
}
