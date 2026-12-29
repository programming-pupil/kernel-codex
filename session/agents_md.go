package session

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
)

// Lesson 81: the rules that hold where the session works, the user's and the
// project's (package agentsmd).

// agentsMD is what to tell the model of the rules, after items: nothing, or
// one message. What the user should know of them, they are told.
func (tc *turnContext) agentsMD(items []codexapi.Item) []codexapi.Item {
	if tc.cfg.AgentsMD == nil {
		return nil
	}
	rules, warnings := tc.cfg.AgentsMD.Read(tc.cfg.where())
	it, ok := rules.Tell(items)
	if !ok {
		return nil
	}
	for _, w := range warnings {
		tc.emit(TurnEvent{engine.Warning{Message: w}})
	}
	return []codexapi.Item{it}
}
