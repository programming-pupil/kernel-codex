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

// lines are what is told of e, one line for each thing, in order. Codex's
// names, and its order.
func (e Context) lines() []line {
	var out []line
	for _, l := range []struct{ name, value string }{
		{"cwd", e.Cwd}, {"shell", e.Shell}, {"os", e.OS}, {"current_date", e.Date}, {"timezone", e.Timezone},
	} {
		if l.value != "" {
			out = append(out, line{l.name, "  <" + l.name + ">" + escape(l.value) + "</" + l.name + ">"})
		}
	}
	return out
}

// line is one thing told, as it stands in the message.
type line struct{ name, text string }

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

// Tell is the message that tells the model of e, after items, what it was
// sent so far; false if there is nothing to tell.
func (e Context) Tell(items []codexapi.Item) (codexapi.Item, bool) {
	for _, it := range items {
		if _, ok := told(it); ok {
			return codexapi.Item{}, false
		}
	}
	return message(e.lines())
}

// message is the message that says lines; false if there are none.
func message(lines []line) (codexapi.Item, bool) {
	if len(lines) == 0 {
		return codexapi.Item{}, false
	}
	body := "\n"
	for _, l := range lines {
		body += l.text + "\n"
	}
	return fragment.New(fragment.EnvironmentContext, body), true
}

// told is what it says of the environment, if that is what it is.
func told(it codexapi.Item) (string, bool) {
	if it.Type != "message" || it.Role != fragment.User || len(it.Content) != 1 {
		return "", false
	}
	return fragment.Body(fragment.EnvironmentContext, it.Content[0].Text)
}
