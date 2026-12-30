// Package environment tells the model where it works: in which directory, in
// which shell, on which system, on what day. Lesson 80.
//
// A model knows none of it, and mostly does not say so. Asked for last
// Friday's date, gpt-6-luna said "10 April" one time and "23 May" another,
// and no more than that; it was 2 May. It is told what it would otherwise
// guess, and guess wrong: once, before the user's first words, in five
// lines. What a command would tell it as well, and only when it matters, it
// can go and see: the files there, the branch. What it has no use for it is
// not told: the user's name, the computer's.
//
// All of it may change while a session goes on, and what was sent must not:
// the server's cache serves a request as far as it begins like one before,
// and what the model did, it did by what it was told then. gpt-6-luna dated
// a note 2031-05-06, on that day; asked on the 12th whether the date was
// right, with the day at the top of the session changed to the 12th, it
// "corrected" the note, three times of three; with the 12th said at the end,
// it left it, three of three. So a change is said at the end, and only what
// changed: the rest was said before, and still holds.
//
// What the model was told last is not kept anywhere: the history says
// (package worldstate). So it is right for a session resumed, forked, or taken
// back to before a change, and for one whose user writes such a message
// themselves: what they got wrong is put right after it.
//
// Codex has it in core/src/context/world_state/environment.rs, in the same
// words. It does not say the system.
package environment

import (
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Config says how a session tells the model of its environment. The zero
// Config says all there is to say, of this computer.
type Config struct {
	// OS is the system the commands run on, as the model reads it: "Linux",
	// say, for a program whose commands run in a container. "": this
	// computer's. A model that is not told takes its guess from the shape of
	// the directory's path: in /Users it wrote for macOS, in /work, with the
	// same shell, for Linux.
	OS string
	// Zone is the user's time zone, which says what day it is: for a program
	// that serves users elsewhere, one each. nil: this computer's, as it is
	// set at the time (clock.Zone).
	Zone *time.Location
	// NoTime leaves out the day and the time zone. Codex's
	// include_environment_context_time, off.
	NoTime bool
}

// Context is an environment, as it is told. "" is what is not known, or not
// to be said.
type Context struct {
	Cwd      string // an absolute path
	Shell    string // its name: zsh
	OS       string
	Date     string // 2031-05-06, where the user is
	Timezone string // Asia/Tokyo
}

// At is the environment of a session that works in cwd, with shell, at now;
// a zero now is one the clock would not say.
func (c Config) At(cwd, shell string, now time.Time) Context {
	e := Context{Cwd: cwd, Shell: shell, OS: c.OS}
	if e.OS == "" {
		e.OS = system(runtime.GOOS)
	}
	if !c.NoTime && !now.IsZero() {
		in := c.Zone
		if in == nil {
			in = clock.Zone()
		}
		e.Date, e.Timezone = clock.Day(now, in)
	}
	return e
}

// system is the name people know a system by, for Go's.
func system(goos string) string {
	switch goos {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "freebsd":
		return "FreeBSD"
	}
	return goos
}

// things are the names of what is told, in order: Codex's, but for os.
var things = []string{"cwd", "shell", "os", "current_date", "timezone"}

// lines are what is told of e, a line for each of things: "" for one that is
// not known.
func (e Context) lines() map[string]string {
	out := map[string]string{}
	for i, value := range []string{e.Cwd, e.Shell, e.OS, e.Date, e.Timezone} {
		if value != "" {
			out[things[i]] = "  <" + things[i] + ">" + escape(value) + "</" + things[i] + ">"
		}
	}
	return out
}

// gone is the line that takes back what was told of a thing, now that it is
// not known any more: the clock has stopped, say. Codex's words.
func gone(thing string) string { return "  <" + thing + ` status="unavailable" />` }

// escape keeps a value on its line and between its marks: the name of a
// directory may hold any character but a slash.
func escape(value string) string {
	return marks.Replace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}
		return r
	}, value))
}

var marks = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// Tell is the message that tells the model of e, after items, which it was
// sent before. false: it knows.
func (e Context) Tell(items []codexapi.Item) (codexapi.Item, bool) { return worldstate.One(items, e) }

// Kind is the environment's name (worldstate.Section).
func (Context) Kind() fragment.Kind { return fragment.EnvironmentContext }

// Say is what to tell of e a model that was told told before: all of e if it
// was never told, else the things that are not as it was last told. "": they
// all are.
func (e Context) Say(told []string) string {
	now, last := e.lines(), lastOf(told)
	body := "\n"
	for _, thing := range things {
		line := now[thing]
		if line == "" && last[thing] != "" {
			line = gone(thing)
		}
		if line != last[thing] {
			body += line + "\n"
		}
	}
	if body == "\n" {
		return ""
	}
	return body
}

// lastOf is what was last told of each thing: its line, as lines has it. Who
// wrote it may not have kept to kcodex's lines (fragment.Told).
func lastOf(told []string) map[string]string {
	last := map[string]string{}
	for _, body := range told {
		for _, thing := range things {
			opening, closing := "<"+thing+">", "</"+thing+">"
			at := strings.LastIndex(body, opening)
			if value, _, ok := strings.Cut(body[at+1:], closing); at >= 0 && ok {
				last[thing] = "  <" + value + closing
			}
			if strings.LastIndex(body, strings.TrimSpace(gone(thing))) > at {
				last[thing] = gone(thing)
			}
		}
	}
	return last
}
