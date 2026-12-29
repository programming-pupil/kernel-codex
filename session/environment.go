package session

import (
	"cmp"
	"os"
	"time"

	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 80: where the model works, told before it asks (package
// environment). Which directory is the turn's (Config.Cwd, a setting),
// which day the clock's.

// today is the day where the user is, for what kcodex dates itself: by the
// clock and in the zone the model is told of, so that the two agree.
func (c *Config) today() string {
	var e environment.Config
	if c.Environment != nil {
		e = *c.Environment
	}
	e.NoTime = false
	at, err := c.clock().Now()
	if err != nil {
		at = time.Now()
	}
	return e.At("", "", at).Date
}

// environment is where the model works, now. nil: it is not told.
func (c *Config) environment() worldstate.Section {
	if c.Environment == nil {
		return nil
	}
	var now time.Time
	if !c.Environment.NoTime { // a clock that is not needed is not asked
		if at, err := c.clock().Now(); err == nil {
			now = at
		}
	}
	shell := cmp.Or(c.Shell.Kind, usershell.Sh) // the zero Shell is /bin/sh
	return c.Environment.At(c.where(), string(shell), now)
}

// where is the directory the session works in.
func (c *Config) where() string {
	if c.Cwd != "" {
		return c.Cwd
	}
	cwd, _ := os.Getwd() // where the commands run then; "" if it is gone
	return cwd
}
