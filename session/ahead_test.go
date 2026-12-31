package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// order is what items are, a word each.
func order(items []codexapi.Item) (out []string) {
	for _, it := range items {
		k, _ := fragment.KindOf(it)
		switch {
		case k != "":
			out = append(out, string(k))
		case it.IsToolCall():
			out = append(out, it.CallID)
		case it.IsToolOutput():
			out = append(out, "→"+it.CallID)
		case it.Type == "message":
			out = append(out, it.Role+" "+textOf(it))
		default:
			out = append(out, it.Type)
		}
	}
	return out
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%q, want\n%q", what, got, want)
	}
}

// TestSince: what of what came after goes after the summary, and what is told anew.
func TestSince(t *testing.T) {
	call, script := modeltest.Call("c1", "lookup", `{}`), modeltest.CustomCall("c0", "exec", "")
	text := codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "想"}}}
	brought := codexapi.ContextOutput("open_file", "a.go")
	all := []codexapi.Item{
		modeltest.Thought(""), text, call, codexapi.ToolOutput(call, "ok"),
		codexapi.ConfigurationUpdate("high"),
		fragment.New(fragment.EnvironmentContext, "x"), fragment.New(fragment.AgentsMD, "x"), fragment.New(fragment.ModelInstructions, "x"),
		fragment.New(fragment.RemovedTools, "x"), {Type: "additional_tools"},
		fragment.New(fragment.TurnAborted, "x"), brought, codexapi.UserMessage("接着干"),
		codexapi.ScriptNotice(script, 3, "done"),
	}
	got := since(all)
	same(t, "what stays", order(got), []string{"reasoning", "c1", "→c1", "turn_aborted", order([]codexapi.Item{brought})[0], "user 接着干", "→c0"})
	if got[1].ID != "" || all[2].ID == "" {
		t.Errorf("the call is %q, and was %q", got[1].ID, all[2].ID)
	}
	// The script's call is in what was summed up: what it says comes on its own.
	short := []codexapi.Item{fragment.New(fragment.ConversationSummary, "x")}
	if in := follows(short, got, false); modeltest.PairingError(in) != nil || len(in) != 1+len(got) || slices.ContainsFunc(in, func(it codexapi.Item) bool { return it.CallID == "c0" }) {
		t.Errorf("%q: %v", order(in), modeltest.PairingError(in))
	}
}

// TestBegunIn: the model is told of what it started before the summary, and not of what it has
// before it.
func TestBegunIn(t *testing.T) {
	run, poll := modeltest.Call("c1", "exec_command", `{}`), modeltest.Call("c2", "write_stdin", `{}`)
	script, wait := modeltest.CustomCall("c3", "exec", ""), modeltest.Call("c4", "wait", `{}`)
	items := []codexapi.Item{
		run, codexapi.ToolOutput(run, "Wall time: 1 seconds\n"+unifiedexec.RunsOn(12)+"\nOutput:\n"),
		poll, codexapi.ToolOutput(poll, unifiedexec.RunsOn(1)+"\nOutput:\n"),
		script, codexapi.ToolOutput(script, "Script running with cell ID 4\n"),
		wait, codexapi.ToolOutput(wait, "Script running with cell ID 3\n"),
	}
	command := func(id int) worldstate.StartedCommand {
		return worldstate.StartedCommand{Command: worldstate.Command{ID: id}}
	}
	got := begunIn(items, worldstate.Started{Commands: []worldstate.StartedCommand{command(1), command(12)}, Scripts: []worldstate.StartedScript{{Cell: 3}, {Cell: 4}}})
	if len(got.Commands) != 1 || got.Commands[0].ID != 1 || len(got.Scripts) != 1 || got.Scripts[0].Cell != 3 {
		t.Errorf("%+v", got)
	}
}
