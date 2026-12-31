package session

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 104: a summary of the first part of a conversation, with the rest of it after that as it is.

// since is items, what came after the part that was summed up, as it goes after the summary.
// What was said and done is there, word for word. What is not:
//
//   - What the model is told of how things are, and which tools there are. It was told that as
//     one who knew what it had been told before, and only what was another since. That is
//     gone; so it is told all of it anew, as after any summary, and as it is by now.
//   - What it thought. That is for the server that made it, which made it of a conversation
//     that is not this one any more. OpenAI's takes it (2026-12-31, once), and says of its
//     models from gpt-6.2 on that it leaves it out in this case. Codex leaves it out since
//     pull request 68315, December 2026.
//   - The effort it was asked with (Lesson 24): the request has the one of now at its top.
func since(items []codexapi.Item) []codexapi.Item {
	out := slices.DeleteFunc(declared.Without(items), func(it codexapi.Item) bool {
		k, _ := fragment.KindOf(it)
		return isSealedThought(it) || it.Type == "configuration_update" || slices.Contains(worldKinds, k)
	})
	for i, it := range out {
		if it.IsToolCall() {
			out[i].ID = "" // the server knows it by the thought before it
		}
	}
	return out
}

// begunIn is s without what a call in items started: the model has that call before it.
func begunIn(items []codexapi.Item, s worldstate.Started) worldstate.Started {
	calls := map[string]string{}
	for _, it := range items {
		switch name := calls[it.CallID]; {
		case it.IsToolCall():
			calls[it.CallID] = it.QualifiedName()
		case name == "exec_command":
			s.Commands = slices.DeleteFunc(s.Commands, func(c worldstate.StartedCommand) bool {
				return slices.Contains(strings.Split(it.Result().String(), "\n"), unifiedexec.RunsOn(c.ID))
			})
		case name == "exec":
			id, runs := tools.StillRuns(it.Result().String())
			s.Scripts = slices.DeleteFunc(s.Scripts, func(c worldstate.StartedScript) bool { return runs && c.Cell == id })
		}
	}
	return s
}
