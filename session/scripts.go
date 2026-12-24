package session

import "context"

// Lesson 72: a script that the model started may run on when its turn is
// over. It is the session's then, as a command is (Lesson 50), with one
// difference: what it does, it does by calls of the session's tools, and
// those are calls of the turn that started it. They have its tools and its
// settings, and their events carry its id, though another turn may be
// running, or none. Codex does the same (CodeModeCellDelegate, core/src/
// tools/code_mode/delegate.rs).

// stopScripts stops the scripts that run, in the background or not, and
// waits for them as long as for a turn, interruptGrace. It returns their
// cell IDs. A script nothing can stop is left behind: it does nothing any
// more that anyone sees.
func (s *Session) stopScripts() []int {
	ctx, cancel := context.WithTimeout(context.Background(), interruptGrace)
	defer cancel()
	return s.cells.Stop(ctx)
}

// RunningScripts are the cell IDs of the scripts that run, the oldest first.
func (s *Session) RunningScripts() []int { return s.cells.Running() }

// keepWaits keeps what the turn now over waits for, if a script runs: it may
// be the turn's, and call a tool of the host's in the next one. Once none
// runs, there is nothing to keep.
func (s *Session) keepWaits() {
	if len(s.cells.Running()) == 0 {
		s.late = nil
		return
	}
	if s.late == nil {
		s.late = map[string]*waits{}
	}
	s.late[s.active.id] = s.active.waits
}
