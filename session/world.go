package session

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/toolsearch"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 83: all that the model has to know as it is now, in one place
// (package worldstate).

// world is all of it, for a model that was sent items, in the order it is told:
// the instructions, if they are others than it has (Lesson 84); the user's own
// (Lesson 82), right after them; where there are tools to look for (Lesson 84);
// the rules of the directory (Lesson 81); what runs, and what the user is asked
// about (Lesson 113), after them, for a rule may say otherwise, and it is not so;
// where the directory is (Lesson 80); the commands it left running; and the
// administrator's (Lesson 82), last: of two that disagree, the model goes by the
// later one. So new instructions, which come long after what was added to the
// old ones, have that said again after
// them (worldstate.Over).
//
// Two things the model is told as well are not here. What the program brings
// comes with the user's words, each time or not at all (Lesson 82): that it is
// not brought does not say that it is gone. And the time is told by how long
// ago it was, not because it is another, which it always is (Lesson 68).
func (tc *turnContext) world(items []codexapi.Item) []worldstate.Section {
	c := &tc.cfg
	return []worldstate.Section{
		tc.instructions(items),
		worldstate.Over(fragment.ModelInstructions, fragment.DeveloperInstructions, fragment.ForUser(c.DeveloperInstructions)),
		tc.sources(items),
		tc.agentsMD(),
		tc.permissions(items),
		c.environment(),
		tc.commands(items),
		worldstate.Over(fragment.ModelInstructions, fragment.ManagedInstructions, fragment.ForAdmin(c.ManagedInstructions)),
	}
}

// worldKinds are the kinds of what world tells. Lesson 104.
var worldKinds = []fragment.Kind{fragment.ModelInstructions, fragment.DeveloperInstructions, fragment.Tools, fragment.AgentsMD,
	fragment.Permissions, fragment.EnvironmentContext, fragment.CommandSessions, fragment.ManagedInstructions}

// catchUp is what to tell the model, after items, for it to know the world as
// it is: before the user's words as a turn starts, and before each request, for
// what changes while it runs. The tools it has are first (Lesson 85), then what it had
// going, and has no more (Lesson 99); last what it is to know of the session this one was
// opened from (Lesson 109), for the user's words are about that.
func (tc *turnContext) catchUp(items []codexapi.Item) []codexapi.Item {
	return slices.Concat(tc.tools(items).changed(items), tc.startedGone(items), worldstate.Tell(items, tc.world(items)...), tc.opened(items))
}

// instructions are what the model goes by, on the turn's model. nil: what it
// was told, whatever that was. Lesson 84.
func (tc *turnContext) instructions(items []codexapi.Item) worldstate.Section {
	c := &tc.cfg
	if c.InstructionsNow == nil {
		return nil
	}
	if tc.prompt == nil { // the turn keeps its model, and its config, to its end
		now := c.InstructionsNow(c, c.model())
		tc.prompt = &now
	}
	return worldstate.Instructions(items, fragment.ForModel(*tc.prompt))
}

// sources are where the tools come from that the model has to look for, as of
// the request the turn is at. nil: the description of tool_search says it.
// Lesson 84.
func (tc *turnContext) sources(items []codexapi.Item) worldstate.Section {
	if !tc.cfg.TellSources {
		return nil
	}
	return toolsearch.Sources(tc.tools(items).later)
}

// commands are the commands the model left running, in this session: one that
// is resumed has none, whatever its history says. nil: the model is not told of
// them.
func (tc *turnContext) commands(items []codexapi.Item) worldstate.Section {
	if !tc.cfg.TellCommands {
		return nil
	}
	c := worldstate.Commands{Heard: slices.ContainsFunc(items, func(it codexapi.Item) bool {
		return it.IsToolOutput() && unifiedexec.SaysRunsOn(it.Output)
	})}
	for _, i := range tc.terminals.Handed() {
		c.List = append(c.List, worldstate.Command{ID: i.ID, Exited: !i.Running})
	}
	if len(c.List) > 0 {
		c.NoPoll = !tc.cfg.Offers(tc.cfg.model())("write_stdin")
	}
	return c
}
