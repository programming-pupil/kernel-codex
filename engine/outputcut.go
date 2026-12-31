package engine

import "github.com/programming-pupil/kernel-codex/codexapi"

// OutputCut: the model got only a part of what the call returned, the start
// and the end of it. ToolDone.Output has all the tool gave: without this,
// whoever watches would think that the model read as much.
//
// It comes as the result goes into the history. That is before the call's
// ToolDone as a rule, and after it if the results of earlier calls had to be
// waited for. A call made by another (ToolStarted.Parent) has none: its result
// goes to who made it, whole. Codex tells the client nothing; the model finds a
// warning in the result. Lesson 91.
type OutputCut struct {
	CallID string
	codexapi.Cut
	// ToFit says that it got less than its model keeps where there is room: there is little
	// left in the conversation. Lesson 106.
	ToFit bool
}

func (OutputCut) isEvent() {}
