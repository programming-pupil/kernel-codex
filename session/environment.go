package session

import (
	"cmp"
	"os"
	"time"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 80: where the model works, told before it asks (package
// environment). Which directory is the turn's (Config.Cwd, a setting),
// which day the clock's.

// environment is what to tell the model of where it works, after items:
// nothing, or one message.
func (c *Config) environment(items []codexapi.Item) []codexapi.Item {
	if c.Environment == nil {
		return nil
	}
	cwd := c.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd() // where the commands run then; "" if it is gone
	}
	var by clock.Clock = clock.System{}
	if c.Clock != nil {
		by = c.Clock
	}
	var now time.Time
	if !c.Environment.NoTime { // a clock that is not needed is not asked
		if at, err := by.Now(); err == nil {
			now = at
		}
	}
	shell := cmp.Or(c.Shell.Kind, usershell.Sh) // the zero Shell is /bin/sh
	if it, ok := c.Environment.At(cwd, string(shell), now).Tell(items); ok {
		return []codexapi.Item{it}
	}
	return nil
}
