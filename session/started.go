package session

import (
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 99: what the model has going when its conversation is made short.

// started is that, as the program has it now: the commands the model may poll, the
// scripts it may wait for, and what those have stored. It is told where the summary
// is, whoever wanted that and whenever, in the same line of the session's file. So
// it is all from before the summary: nothing is started while the model writes one,
// but by a script that runs meanwhile, whose call goes too.
//
// What the model did not start, or has the end of, is not in it; nor are commands
// for one that is not told of them (Config.TellCommands).
func (tc *turnContext) started() (s worldstate.Started) {
	if tc.cfg.TellCommands {
		for _, i := range tc.terminals.Handed() {
			c := worldstate.StartedCommand{Command: worldstate.Command{ID: i.ID, Exited: !i.Running}, Line: i.Command}
			if dir := tc.terminals.Dir(i.ID); dir != tc.cfg.Cwd {
				c.Dir = dir
			}
			s.Commands = append(s.Commands, c)
		}
	}
	scripts, stored := tc.cells.Kept()
	for _, c := range scripts {
		s.Scripts = append(s.Scripts, worldstate.StartedScript{Cell: c.ID, Source: c.Source, Over: c.Over})
	}
	if m := tc.cfg.model(); len(scripts) > 0 {
		s.NoWait = tc.cfg.toolMode(m) == models.ToolModeDirect || !tc.cfg.Offers(m)("wait")
	}
	s.Stored = stored
	return s
}
