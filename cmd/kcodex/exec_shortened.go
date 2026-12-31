package main

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/shorten"
)

// shortened says that what tools returned long ago is short now, for the model: why now,
// how much that makes, and where all of it is. Lesson 101.
func shortened(ev engine.Shortened) string {
	s := fmt.Sprintf("older tool results: %d made short for the model", ev.Outputs)
	if ev.Pictures > 0 {
		s += fmt.Sprintf(" (%s)", plural(ev.Pictures, "picture"))
	}
	s += fmt.Sprintf(", about %s tokens → about %s", thousands(int(ev.Before.Total())), thousands(int(ev.After.Total())))
	switch ev.Why {
	case shorten.Paid:
		s += ". Sent along so far, they have cost what it costs to be rid of them"
	case shorten.Cold:
		s += ". The server has nothing of the conversation in its cache now, so it costs nothing"
	case shorten.Full:
		s += ". That is room enough to go on without a summary"
	case shorten.Heavy:
		s += ". The pictures were getting too large for a request"
	}
	if ev.Dir != "" {
		s += ". All of it is in " + ev.Dir
	}
	return s
}
