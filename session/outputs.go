package session

import (
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 92: an output the model gets a part of is saved whole, in a file, and
// the model is told where (package spill). Who has the whole of it last, writes
// it down: a command's comes in piece by piece, and what is too much for memory
// is gone before there is a result (tools/unifiedexec); of anything else the
// result is the whole, and the last to have it is what records it, here.

// saving is how the outputs of a turn are saved: where, and what the turn's
// model can read them with. If how is "", nothing is saved, and what was before
// can be read, with a tool that the model has all the same.
type saving struct {
	folder *spill.Folder
	how    spill.Reader
}

// saving is that of a turn with the settings c. Nothing is saved for a model
// that has no tool to read a file with, nor for one that keeps so little of an
// output that the note would be a good part of it.
func (s *Session) saving(c *Config) saving {
	m := c.model()
	how := tools.OutputReader(c.Engine.Tools, c.Lookup == nil || m.ShellType != models.ShellDisabled)
	if !s.outputs.Worth(m.TruncationPolicy, how) {
		how = ""
	}
	return saving{s.outputs, how}
}

// log is a new output about to come in; nil if it is not to be saved.
func (v saving) log() *spill.File {
	if v.how == "" {
		return nil
	}
	return v.folder.New()
}
