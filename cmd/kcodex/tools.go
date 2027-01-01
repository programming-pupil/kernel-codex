package main

import (
	"context"
	"os"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/tools"
)

// builtinTools are the tools kcodex gives the model in a turn, all of them
// working below root. Each tool brings its own description and code; a
// new tool is one more line here, and neither the engine nor the commands
// change.
func builtinTools(root *os.Root) *tools.Registry {
	return tools.MustRegistry(builtinToolList(root)...)
}

// builtinToolList is the same tools, in the same order, for package kcodex,
// which makes its registry itself (Lesson 16).
func builtinToolList(root *os.Root) []tools.Tool {
	return []tools.Tool{
		tools.ReadFile(root),
		tools.ListDir(root),
	}
}

// execToolList is the tools kcodex exec gives the model: the built-in
// ones, and, with shell, exec_command and write_stdin, which run shell
// commands in the working directory (Lesson 50). Codex gives the model a
// shell by default, and keeps it in a sandbox, behind approvals. kcodex has
// no sandbox yet, so it gives one only where somebody is asked about each
// command (Lesson 110: handsFor), or with the flag that says nobody is:
// -dangerously-bypass-approvals-and-sandbox, Codex's own
// (utils/cli/src/shared_options.rs: "EXTREMELY DANGEROUS. Intended solely
// for running in environments that are externally sandboxed.").
// The same goes for apply_patch, which writes files (Lesson 55).
// update_plan is there only if the config asks for it (Lesson 58).
func execToolList(root *os.Root, shell bool, cfg config.ToolsConfig) []tools.Tool {
	ts := builtinToolList(root)
	if shell {
		ts = append(ts, tools.ExecCommand(), tools.WriteStdin(), tools.ApplyPatch())
	}
	if cfg.UpdatePlan.Enabled {
		ts = append(ts, tools.UpdatePlan())
	}
	return ts
}

// execTools is execToolList and what the features give besides: view_image
// (Lesson 59), below root as read_file is; with a shell nobody is asked about,
// anywhere, as the commands are. table is the config's features.
//
// And the tools of time (Lesson 68), for a model whose catalog entry lists
// them. curr_time always: without a shell there is no date to run. sleep
// only with one: a model that can but read files here has nothing to wait
// for. Codex gives it both, shell or not. The two cost gpt-6-luna 91 tokens
// in every request.
func execTools(root *os.Root, h hands, cfg config.ToolsConfig, table map[string]bool) []tools.Tool {
	ts := execToolList(root, h.shell, cfg)
	if (h.looks || h.ruled) && !h.shell { // Lesson 111: no patch of its would be let through
		ts = append(ts, tools.ExecCommand(), tools.WriteStdin())
	}
	ts = append(ts, tools.CurrTime())
	on := features.All.Resolve(knownFeatures(table))
	if h.shell && on.Enabled(features.SleepTool) {
		ts = append(ts, tools.Sleep())
	}
	if on.Enabled(features.TokenBudget) { // Lesson 106
		ts = append(ts, tools.GetContextRemaining(), tools.NewContext()) // Lesson 107
	}
	if !on.Enabled(features.ViewImage) {
		return ts
	}
	if h.shell && !h.asks {
		root = nil
	}
	return append(ts, tools.ViewImage(root))
}

// readFileTool is read_file's description. The commands that came before
// the agent loop (debug call, chat and events) give the model this tool
// alone, as they always did. A description needs no directory.
var readFileTool = tools.ReadFile(nil).Spec()

// runTool runs one call of those commands: read_file below root, and no
// other tool. Like every Registry.Run, it always returns a result.
func runTool(root *os.Root, call codexapi.Item) string {
	return tools.MustRegistry(tools.ReadFile(root)).Run(context.Background(), call)
}
