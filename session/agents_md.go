package session

import (
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 81: the rules that hold where the session works, the user's and the
// project's (package agentsmd).

// agentsMD are the rules as they are now, read again each time. nil: nobody
// asked for them. What the user should know of them, they are told.
func (tc *turnContext) agentsMD() worldstate.Section {
	if tc.rules == nil {
		return nil
	}
	p := tc.cfg.Permissions // those of the turn: Lesson 119
	if a := tc.cfg.AgentsMD; a != nil && a.Permissions != nil {
		p = a.Permissions
	}
	rules, warnings := tc.rules.ReadBy(tc.cfg.where(), p)
	for _, w := range warnings {
		tc.emit(TurnEvent{engine.Warning{Message: w}})
	}
	return rules
}

// TellsProject says whether a session that starts with c is told the rules of
// the project it works in, if there are any: not where they are not wanted,
// or the user said not to trust it.
func (c *Config) TellsProject() bool {
	a := c.AgentsMD
	return a != nil && !a.NoProject && (a.Untrusted == nil || !a.Untrusted(c.where()))
}

// AgentsMD are the files the model was last told the rules of, in the order
// they are told in. nil: none.
func (s *Session) AgentsMD() []agentsmd.Source {
	if s.rules == nil {
		return nil
	}
	return s.rules.Last().Sources
}
