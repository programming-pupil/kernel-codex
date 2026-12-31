package engine

import "github.com/programming-pupil/kernel-codex/turndiff"

// TurnDiff: the turn has changed files. It has all that changed in the turn
// so far, not only what is new: a client shows the last one, and drops the
// one before. One with no Text says that nothing
// is left of the changes. The session sends it (Lesson 57), one more as
// the turn ends if the files have changed since. In the session's file is which
// files there are in it, and not the text (rollout.FilesChanged, Lesson 109).
// Codex's TurnDiff event has the text alone; its app-server passes it on
// as turn/diff/updated.
type TurnDiff struct {
	turndiff.Diff
}

func (TurnDiff) isEvent() {}
