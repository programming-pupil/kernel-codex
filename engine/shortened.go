package engine

import (
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Shortened: what tools returned long ago gave way to a few lines each, and the path of a
// file that has all of it. The session sends it; no model was asked. Whoever shows the
// conversation goes on showing all that was said: it is the model that reads less from
// here on. Lesson 101.
type Shortened struct {
	// Why is why now.
	Why shorten.Why
	// Outputs is how many results there are, and Pictures how many of them were one.
	Outputs, Pictures int
	// Dir is the folder with what they said; "": all of it was in files before.
	Dir string
	// Before is about how big the next request would have been, and After about how big it
	// is now.
	Before, After tokencount.Size
}

func (Shortened) isEvent() {}
