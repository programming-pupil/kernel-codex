package main

import (
	"context"
	"os"

	"github.com/programming-pupil/kernel-codex/codexapi"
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

// readFileTool is read_file's description. The commands that came before
// the agent loop (debug call, chat and events) give the model this tool
// alone, as they always did. A description needs no directory.
var readFileTool = tools.ReadFile(nil).Spec()

// runTool runs one call of those commands: read_file below root, and no
// other tool. Like every Registry.Run, it always returns a result.
func runTool(root *os.Root, call codexapi.Item) string {
	return tools.MustRegistry(tools.ReadFile(root)).Run(context.Background(), call)
}
