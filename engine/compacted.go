package engine

import "github.com/programming-pupil/kernel-codex/tokencount"

// Lesson 95: the conversation gave way to a summary of it. The session sends
// these; the engine knows of no summary.

// NoSummary: request N was for a summary, and its reply, though it came whole,
// has none: Why is what it was instead ("it called exec_command"). Again says
// that the model is asked once more. If it is not, the turn ends with an error,
// and the conversation is as it was.
type NoSummary struct {
	N     int
	Why   string
	Again bool
}

// Compacted: a summary took the place of the conversation. It is in the history,
// and in the session's file, by now. Codex says no more than "Context compacted";
// what the summary says it keeps to itself, and people ask to see it
// (openai/codex#21468). It is what the model knows from here on: if something is
// missing, the user can say so.
type Compacted struct {
	Summary string // as the model wrote it
	// Said is how many messages of the user's stayed, word for word; Left how
	// many did not, this time and before.
	Said, Left int
	// Before is about how big the next request would have been, but for the
	// user's words, and After about how big it is now.
	Before, After tokencount.Size
}

func (NoSummary) isEvent() {}
func (Compacted) isEvent() {}
