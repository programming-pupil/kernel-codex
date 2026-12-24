package session

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 54: the commands of a session run in the user's shell, with a
// snapshot of what its startup files set up.

// commands is how the commands of a turn with config c start; snapshots
// are the session's.
func (c *Config) commands(snapshots *usershell.Snapshots) usershell.Commands {
	return usershell.Commands{User: c.Shell, NoLogin: c.NoLoginShell, Snapshots: snapshots}
}

// commands is how the commands of a turn that runs with cfg start. It has
// the snapshot for the turn's working directory taken, if it is not there
// yet, and does not wait for it. It is called as the session starts, so
// that the snapshot is there by the first command, a reply later as a
// rule; and as each turn does, which may run elsewhere (Lesson 23).
func (s *Session) commands(cfg *Config) usershell.Commands {
	if cfg.SnapshotDir == "" {
		return cfg.commands(nil) // turned off, now if not before (Refresh)
	}
	if s.snapshots == nil {
		s.snapshots = usershell.NewSnapshots(usershell.SnapshotOptions{Shell: cfg.Shell, Dir: cfg.SnapshotDir, ID: s.id, Env: cfg.CommandEnv,
			Report: func(err error) {
				select {
				case s.noSnapshot <- err:
				default: // one is waiting to be told already
				}
			}})
	}
	s.snapshots.Prepare(cfg.Cwd)
	return cfg.commands(s.snapshots)
}

// warnNoSnapshot says why the commands run without a snapshot, in the turn
// running, if any. What a startup file sets up for a terminal, a PATH, an
// alias, is not there in a login shell: the user, who sees "command not
// found" for a command that works in the terminal, is to know why. Codex
// says it in its log alone.
func (s *Session) warnNoSnapshot(err error) {
	id := ""
	if s.active != nil {
		id = s.active.id
	}
	s.deliver(Event{ID: id, Msg: TurnEvent{engine.Warning{
		Message: fmt.Sprintf("commands run without a shell snapshot, as login shells: %v", err)}}})
}
