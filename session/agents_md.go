package session

import (
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
)

// Lesson 81: the rules that hold where the session works, the user's and the
// project's (package agentsmd).

// agentsMD is what to tell the model of the rules, after items: nothing, or
// one message. What the user should know of them, they are told.
func (tc *turnContext) agentsMD(items []codexapi.Item) []codexapi.Item {
	if tc.rules == nil {
		return nil
	}
	rules, warnings := tc.rules.Read(tc.cfg.where())
	for _, w := range warnings {
		tc.emit(TurnEvent{engine.Warning{Message: w}})
	}
	if it, ok := rules.Tell(items); ok {
		return []codexapi.Item{it}
	}
	return nil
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
