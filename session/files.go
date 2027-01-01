package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 118: what the session's model may read and write (package door). A turn has the door of the folder it
// works in, and its tools open files through that.

// door is that of the session id, which has its outputs in saved; nil: nothing is held back. What kcodex
// keeps for the model, its long outputs and the pictures it had made, it may read, if no line says otherwise.
func (c *Config) door(id string, saved *spill.Folder) (*door.Door, error) {
	if c.Permissions == nil {
		return nil, nil
	}
	also := slices.Clone(saved.Folders())
	if dir := c.ImageGen.SessionDir(id); dir != "" {
		also = append(also, dir)
	}
	return c.Permissions.At(c.where(), also...)
}

// seesAgain says whether the model of the session id can look at the picture at path, which it had: the file
// is there, it has the tool, and it may read it.
func (c *Config) seesAgain(id, path string) bool {
	if !c.looks() {
		return false
	}
	d, err := c.door(id, nil)
	return err == nil && tools.IsPicture(tools.Turn{Cwd: c.Cwd, Pictures: c.ImageGen.SessionDir(id), Door: d}, path)
}
