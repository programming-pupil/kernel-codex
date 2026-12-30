package rollout

import "slices"

// Lesson 92: a session's history names files, the saved outputs. A session forked
// from it has the same words in its history, and has to find the same files.

// AddToolOutputs has m say that its history may speak of what is in folders.
func (m *SessionMeta) AddToolOutputs(folders ...string) {
	all := slices.Clone(m.OutputFolders()) // m may be a copy of another's
	for _, f := range folders {
		if f != "" && !slices.Contains(all, f) {
			all = append(all, f)
		}
	}
	if m.ToolOutputs = nil; len(all) > 0 {
		m.ToolOutputs = &all
	}
}

// OutputFolders are the folders that AddToolOutputs was told of.
func (m *SessionMeta) OutputFolders() []string {
	if m.ToolOutputs == nil {
		return nil
	}
	return *m.ToolOutputs
}
