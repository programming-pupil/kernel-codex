package session

import (
	"time"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Lesson 76: what kcodex says to the model moved to package fragment, whose
// tests have the words, letter by letter. The tests of the lessons before
// know them by the names they had here, and are left as they were.

var (
	turnAbortedMarker  = fragment.Aborted(false, nil).Content[0].Text
	turnAbortedRunning = fragment.Aborted(true, nil).Content[0].Text
	timeUnavailable    = fragment.Text(fragment.TimeUnavailable, fragment.NoTime)
)

func userShellRecord(command string, exitCode int, took time.Duration, output string) string {
	return fragment.ShellCommand(command, exitCode, took, output).Content[0].Text
}

func reminder(items []codexapi.Item, by clock.Clock, every time.Duration) string {
	it, ok := tellTime(items, by, every)
	if !ok {
		return ""
	}
	return it.Content[0].Text
}
