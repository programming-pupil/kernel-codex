package rollout

import (
	"encoding/json"
	"slices"

	"github.com/programming-pupil/kernel-codex/dynamic"
)

// Lesson 67: the tools a session's host gave it may be replaced while the
// session runs. The first line of the file is written once, and says what
// they were as the session started; each replacement is a line of its own,
// with all the tools there are from then on, none left out: whoever reads
// the file back needs the last such line and nothing before it.

// DynamicToolsLine is the host's tools replaced: DynamicTools. Codex's
// RolloutItem::DynamicToolsUpdated, with the same payload. A kcodex from
// before Lesson 67 skips it, as it does every line it does not know, and
// goes on with the tools of the first line.
const DynamicToolsLine = "dynamic_tools_updated"

// DynamicTools is what a DynamicToolsLine says: whose tools, and all of
// them. An empty list is a session whose tools were taken away.
//
// It names the session, though the line is in the session's own file,
// because it may not be: a fork's lines begin with those of the session it
// was forked from, read from the other's file or copied, and a replacement
// among them was the other's.
type DynamicTools struct {
	ThreadID string         `json:"thread_id"`
	Tools    []dynamic.Tool `json:"tools"`
}

// ToolsReplaced is the line that says session id has the tools ts from
// here on.
func ToolsReplaced(id string, ts []dynamic.Tool) Item {
	if ts == nil {
		ts = []dynamic.Tool{} // "tools":[], not null
	}
	return Item{Type: DynamicToolsLine, Payload: DynamicTools{ThreadID: id, Tools: ts}}
}

// SetDynamicTools has m say that the session starts with the tools ts.
func (m *SessionMeta) SetDynamicTools(ts []dynamic.Tool) {
	m.DynamicTools = nil
	if len(ts) > 0 {
		m.DynamicTools = &ts
	}
}

// HostTools are the tools the session's host gave it last: those of the
// last replacement written, or, with none, of the first line. nil: none.
//
// Only the lines of the session's own file count, and of these only those
// that name the session (DynamicTools). What a session rolled back has of
// its older file (Inherited) names it too, but may be older than its first
// line, which has the tools it had as it was rolled back.
func (s *Saved) HostTools() []dynamic.Tool {
	for _, l := range slices.Backward(s.Lines[s.Inherited:]) {
		if ts, ok := s.Meta.replaced(l); ok {
			return ts
		}
	}
	if ts := s.Meta.DynamicTools; ts != nil {
		return *ts
	}
	return nil
}

// replaced are the tools l says m's session has from there on, if it does.
// A line that has no list says nothing: it does not take the tools away.
func (m *SessionMeta) replaced(l Line) ([]dynamic.Tool, bool) {
	if l.Type != DynamicToolsLine {
		return nil, false
	}
	var d DynamicTools
	if json.Unmarshal(l.Payload, &d) != nil || d.ThreadID != m.ID || d.Tools == nil {
		return nil, false
	}
	return d.Tools, true
}

// ToolsIn are the host's tools l names, whichever session's they are: a
// first line does, and a DynamicToolsLine. A session forked has calls in its
// history to the tools of the one it was forked from.
func ToolsIn(l Line) []dynamic.Tool {
	switch l.Type {
	case SessionMetaLine:
		var m SessionMeta
		if json.Unmarshal(l.Payload, &m) == nil && m.DynamicTools != nil {
			return *m.DynamicTools
		}
	case DynamicToolsLine:
		var d DynamicTools
		if json.Unmarshal(l.Payload, &d) == nil {
			return d.Tools
		}
	}
	return nil
}
