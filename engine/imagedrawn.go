package engine

import "github.com/programming-pupil/kernel-codex/codexapi"

// ImageDrawn: a picture was made for a call of imagegen. It comes before
// the call's ToolDone, and is for whoever shows the picture, or adds up
// what the session costs: the picture itself is in the call's result, a
// lighter copy, and in the file. Not written down: the result is in the
// history. Codex's ImageGenerationEnd event. Lesson 69.
type ImageDrawn struct {
	CallID string
	// Path is the file; "" if it was not saved, and NotSaved is why.
	Path     string
	NotSaved error
	// From names the pictures it was made from, those that were sent: a
	// path, quoted, or a few words for one that has none.
	From []string
	// Quality and Size are what the server says it made, and Usage what it
	// counts: not among the tokens of the session's model.
	Quality, Size string
	Usage         codexapi.ImageUsage
}

func (ImageDrawn) isEvent() {}
