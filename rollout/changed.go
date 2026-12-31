package rollout

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/turndiff"
)

// Lesson 109: which files the session has changed. A turn adds that up for the user to see
// (Lesson 57), and forgets it as it ends; the calls are in the file, but a patch may have run
// inside a script, and whether it went in is in what the tool said. So it is written down as
// it happens, a line for each change of the list.
//
// Codex writes down every patch, with all of its text (PatchApplyEnd, rollout/src/policy.rs).

// FilesChanged is the payload of the event line that says so. Each has all that its turn
// has changed so far, and the last one of a turn counts.
type FilesChanged struct {
	Type   string        `json:"type"` // "files_changed"
	TurnID string        `json:"turn_id,omitempty"`
	Files  []ChangedFile `json:"files"`
	// Dropped says that no turn of the session has changed them, but turns it has dropped
	// (DroppedChanges); Untold, that those may have changed others.
	Dropped bool `json:"dropped,omitempty"`
	Untold  bool `json:"untold,omitempty"`
}

// ChangedFile is a file in it, by its whole path.
type ChangedFile struct {
	Status string `json:"status"` // as turndiff.File has it
	Path   string `json:"path"`
	From   string `json:"from,omitempty"`
}

const filesChanged = "files_changed"

// ChangedLine is the line that says what turn has changed so far.
func ChangedLine(turn string, d turndiff.Diff) FilesChanged {
	whole := func(name string) string {
		if name = filepath.FromSlash(name); name == "" || filepath.IsAbs(name) {
			return name
		}
		return filepath.Join(d.Root, name)
	}
	c := FilesChanged{Type: filesChanged, TurnID: turn, Files: make([]ChangedFile, len(d.Files))}
	for i, f := range d.Files {
		c.Files[i] = ChangedFile{Status: f.Status, Path: whole(f.Path), From: whole(f.From)}
	}
	return c
}

// Changed are the files that the session of lines has changed, sorted by path: what they are
// now, against what they were before it first touched them. One that it made and took away
// again is not among them. untold: a patch went in that no line tells of, for a kcodex from
// before Lesson 109 ran it.
func Changed(lines []Line) (files []handoff.File, untold bool) {
	type state struct{ was, is, dropped bool }
	all := map[string]*state{}
	set := func(path string, was, is, dropped bool) {
		if s := all[path]; s != nil {
			s.is, s.dropped = is, s.dropped && dropped
			return
		}
		all[path] = &state{was, is, dropped}
	}
	add := func(c *FilesChanged) {
		for _, f := range c.Files {
			if f.From != "" {
				set(f.From, true, false, c.Dropped)
			}
			set(f.Path, f.Status == "M" || f.Status == "D", f.Status != "D", c.Dropped)
		}
		untold = untold || c.Untold
	}
	var last *FilesChanged
	patches := map[string]bool{} // the calls of apply_patch, by id
	went := false                // one of them went in, in this turn
	end := func() {
		untold = untold || went && last == nil
		if last != nil {
			add(last)
		}
		last, went = nil, false
	}
	for _, l := range lines {
		switch l.Type {
		case EventMsgLine:
			var c FilesChanged
			if json.Unmarshal(l.Payload, &c) != nil {
				continue
			}
			switch {
			case c.Type == "task_started":
				end()
			case c.Type == filesChanged && c.Dropped:
				end()
				add(&c)
			case c.Type == filesChanged:
				last = &c
			}
		case ResponseItemLine:
			var line codexapi.Filed
			if json.Unmarshal(l.Payload, &line) != nil {
				continue
			}
			switch it := codexapi.Item(line); {
			case it.IsToolCall() && it.Name == "apply_patch":
				patches[it.CallID] = true
			case it.IsToolOutput() && patches[it.CallID] && strings.Contains(it.Result().String(), "Success. Updated the following files:"):
				went = true
			}
		}
	}
	end()
	for _, path := range slices.Sorted(maps.Keys(all)) {
		f := handoff.File{Path: path, How: "changed", Dropped: all[path].dropped}
		switch s := all[path]; {
		case !s.was && !s.is:
			continue
		case !s.was:
			f.How = "added"
		case !s.is:
			f.How = "deleted"
		}
		files = append(files, f)
	}
	return files, untold
}

// DroppedChanges is what a session is to have written down, one line or none, that goes on
// without dropped, turns of its own or of the one it is forked from: which files they have
// changed. A rollback "does not revert local file changes" (threadstore's), nor does a fork; and
// who asks what was changed would not hear of them, for their lines are gone with them. As
// spend.Dropped has what they cost.
func DroppedChanges(dropped []Line) []Item {
	files, untold := Changed(dropped)
	if len(files) == 0 && !untold {
		return nil
	}
	c := FilesChanged{Type: filesChanged, Files: make([]ChangedFile, len(files)), Dropped: true, Untold: untold}
	for i, f := range files {
		c.Files[i] = ChangedFile{Status: map[string]string{"added": "A", "changed": "M", "deleted": "D"}[f.How], Path: f.Path}
	}
	return []Item{{Type: EventMsgLine, Payload: c}}
}
