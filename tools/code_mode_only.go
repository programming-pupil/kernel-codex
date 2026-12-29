package tools

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/manual"
)

// Lesson 71: a model that is given exec and no other tool. All it can do
// is to write scripts, so all there is to know of its tools must be in
// exec's description, or be found by a script.

// DirectOnly says of ts that the model calls them itself: a script has none
// of them, and a model that is given exec alone is given these beside it.
// Say it of a tool that waits for a person, or that does what should be
// looked at one by one, a payment, say: in a script it would be a line
// among others, in a loop perhaps.
//
// One that is Deferred too is so only for a model that has the tools
// themselves. Given exec alone, it has no way to find it.
//
// Codex has this for its own tools (ToolExposure::DirectModelOnly), and for
// whole namespaces in its config (code_mode.direct_only_tool_namespaces).
func DirectOnly(ts ...Tool) []Tool {
	out := make([]Tool, len(ts))
	for i, t := range ts {
		out[i] = directOnly{t}
	}
	return out
}

type directOnly struct{ Tool }

func (d directOnly) Unwrap() Tool { return d.Tool }

func (d directOnly) Spec() codexapi.Tool {
	spec := d.Tool.Spec()
	if spec.Type != "namespace" {
		spec.DirectOnly = true
		return spec
	}
	spec.Tools = slices.Clone(spec.Tools)
	for i := range spec.Tools {
		spec.Tools[i].DirectOnly = true
	}
	return spec
}

// WritesScripts says whether exec is among ts: whether the model that has
// them can write scripts.
func WritesScripts(ts []codexapi.Tool) bool { return slices.ContainsFunc(ts, isCodeMode) }

// WithoutScripts is ts without exec, and without wait.
func WithoutScripts(ts []codexapi.Tool) []codexapi.Tool {
	return slices.DeleteFunc(slices.Clone(ts), func(t codexapi.Tool) bool { return isCodeMode(t) || isWait(t) })
}

// codeModeOnlyDescription is exec's for a model that has no other tool.
// That a single call is a script too has to be said: told to write one for
// jobs that take many calls, a model that wants one call is at a loss. And
// that it need not look up what it has just read: told to read a tool's
// description before it calls it, gpt-6-luna printed the one it had, for a
// request and 1,200 tokens.
const codeModeOnlyDescription = `Runs a script you write, in JavaScript. It is how you call your tools: they are functions of the object tools in the script, and there is no other way to them. A single call is a script of one line: text(await tools.NAME({...})). Do in one script all that you need not read in between: go through a list, call several at once, filter, compare, add up, feed one result into the next call. When you must read something to know what to do next, show it, and let the script end.

` + howScripts + `
- ALL_TOOLS is an array of { name, description } of every tool there is. Look there for one that is not below, or is cut short there. What is below needs no second look: call it.

` + manual.Mark

// OnlyScripts is what a request has of ts, all the tools of a turn, for a
// model that calls them in scripts alone: exec, which tells of the others,
// and those a script cannot call (scriptable). stays says of a tool that it
// is to be there all the same, by its name. later are the tools exec does
// not tell of, but for where they come from: tool_search, in exec now, or
// ALL_TOOLS finds them.
//
// With no exec among ts, or nothing for it to call, there is nothing to
// put in scripts: ts, without exec.
func OnlyScripts(ts, later []codexapi.Tool, stays func(name string) bool) []codexapi.Tool {
	i := slices.IndexFunc(ts, isCodeMode)
	if i < 0 {
		return ts
	}
	fns := scriptable(ts, later)
	if len(fns) == 0 {
		return WithoutScripts(ts)
	}
	intro := codeModeOnlyDescription
	if slices.ContainsFunc(ts, isWait) { // Lesson 72
		intro = strings.Replace(intro, howScripts, howScripts+"\n"+howYields, 1)
	}
	parts := pieces(fns)
	var out []codexapi.Tool
	for _, t := range ts {
		switch {
		case isCodeMode(t):
			m := &manual.Manual{Fixed: strings.Replace(t.Description, codeModeDescription, intro, 1), Parts: parts}
			t.Description, t.Manual = m.String(), m
		case t.Type == codexapi.ToolSearchTool:
			continue
		case t.Type == "namespace":
			t.Tools = slices.DeleteFunc(slices.Clone(t.Tools), func(fn codexapi.Tool) bool { return forScripts(t.Name, fn) })
			if len(t.Tools) == 0 {
				continue
			}
		case forScripts("", t) && !stays(t.Name):
			continue
		}
		out = append(out, t)
	}
	return out
}

// pieces is what exec tells of fns, tool by tool, and of each namespace before
// the first of its tools. Those the model has to look for are among them, marked:
// it may have been told of them before. Lesson 86.
func pieces(fns []scriptFn) []manual.Part {
	var out []manual.Part
	about := ""
	for _, f := range fns {
		if f.namespace != about {
			if about = f.namespace; about != "" {
				out = append(out, manual.Part{Space: about, Text: heading(about, f.about), Later: f.later})
			}
		}
		out = append(out, manual.Part{Tool: f.name, Space: about, Text: f.doc(maxListed), Itself: codexapi.QualifiedName(about, f.fn.Name), Later: f.later})
	}
	return out
}

// heading is what is above the tools of a namespace: comments, whatever it
// says of itself.
func heading(namespace, about string) string {
	lines := codemode.Lines(about)
	if lines == nil {
		return "// ## " + namespace
	}
	return "// ## " + namespace + ": " + strings.Join(lines, "\n// ")
}
