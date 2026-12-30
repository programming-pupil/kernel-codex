package tools

import (
	"context"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/spill"
)

// OutputReader is how a model with the tools ts looks up the rest of an output
// it got a part of (package spill): in the shell, if it has exec_command and
// shell says that it gets it; else with read_file. "": it cannot. A tool of the
// same name that is not kcodex's is not counted on. Lesson 92.
func OutputReader(ts []codexapi.Tool, shell bool) spill.Reader {
	has := func(spec codexapi.Tool) bool {
		return slices.ContainsFunc(ts, func(t codexapi.Tool) bool { return t.Name == spec.Name && t.Description == spec.Description })
	}
	if shell && has(execCommandSpec) {
		return spill.ByShell
	}
	if has(readFileSpec) {
		return spill.ByReadFile
	}
	return ""
}

// log is where an output that is about to come in is saved; nil if it is not.
func (t Turn) log() *spill.File {
	if t.Reader == "" {
		return nil
	}
	return t.Outputs.New()
}

type scriptKey struct{}

// forScript says whether the call run under ctx is a script's: its result goes
// to the script, as it is, and the model does not see it. Lesson 92.
func forScript(ctx context.Context) bool {
	is, _ := ctx.Value(scriptKey{}).(bool)
	return is
}
