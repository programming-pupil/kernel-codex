package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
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

// save goes before the gate (throughGate): what is too long for that is saved
// whole, and cut here, so that there is room for the note that says where it is.
// What a tool has cut itself is not too long any more: that tool has saved it.
func (v saving) save(items []codexapi.Item, policy excerpt.Limit) []codexapi.Item {
	if v.how == "" {
		return items
	}
	policy = excerpt.Set(policy)
	most := excerpt.Gate(policy)
	out := slices.Clone(items)
	for i := range out {
		it := &out[i]
		if !it.IsToolOutput() || it.Type == "tool_search_output" {
			continue
		}
		if s := readable(it.Output); !excerpt.Fits(s, most) {
			k, note, left := v.keep(it.Output, policy)
			if _, _, ok := it.Notice(); ok {
				it.Output = excerpt.Middle(s, left)
			} else {
				it.Output, it.Cut = excerpt.Warned(s, left)
				k.On(&it.Cut)
			}
			if note != "" {
				it.Output = spill.After(it.Output, note)
			}
		}
		if it.OutputParts == nil {
			continue
		}
		parts := slices.Clone(it.OutputParts)
		for j := range parts {
			parts[j].Text = readable(parts[j].Text)
		}
		if !excerpt.FitsParts(parts, most) {
			k, note, left := v.keep(excerpt.Text(it.OutputParts), policy) // the pictures stay as they are
			it.OutputParts, it.Cut = excerpt.WarnedParts(parts, left)
			k.On(&it.Cut)
			if note != "" {
				it.OutputParts = append(it.OutputParts, codexapi.TextPart(note))
			}
		}
	}
	return out
}

// keep saves text. note is what the model is told of it, "" if it could not be
// saved, and left how much of the text it gets beside that.
func (v saving) keep(text string, policy excerpt.Limit) (k spill.Kept, note string, left excerpt.Limit) {
	k = v.folder.Save(text)
	if note = k.Note(spill.Part{}, v.how); note == "" {
		return k, "", policy
	}
	return k, note, excerpt.Room(policy, policy, excerpt.Warning(1<<40), "Total output lines: 1000000000\n\n", note)
}
