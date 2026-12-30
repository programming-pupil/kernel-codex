package tools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/toolsearch"
)

// Lesson 71: what there is to read of a tool, for whoever writes a script.
// A model that is given a tool reads its JSON schema in the request. One
// that is given exec alone reads this.

// How long the type of what a tool takes, and of what it gives, may get.
// What the model reads in every request is as long as Codex lets a schema
// be (DEFAULT_MAX_COMPACT_TOOL_SCHEMA_BYTES, 5,000 bytes, Lesson 48). What
// a script looks up in ALL_TOOLS goes nowhere unless the script shows it.
const (
	maxListed = 5000
	maxDoc    = 32 << 10
)

// doc is f as a script's writer reads it: what it is for, and the call,
// its types at most limit bytes long, each.
//
//	// Get one order: its lines, its total.
//	tools.shop__get_order(args: { id: string }): { total: number }
//
// The description is someone else's words, an MCP server's, a host's. As a
// comment, a // before every line, they stay words: a line that says
// "tools.pay(args): string" is not a tool. (Codex puts them there as they
// are, before the declaration: they may have headings, and code of their
// own.)
//
// On one line, for it is in every request of a model that has exec alone.
// The 120 tools of examples/shop make a first request of 5,200 tokens this
// way; laid out as Codex does it, a heading, a code fence and a line for
// each field, 8,400; as JSON schemas, 7,400.
func (f scriptFn) doc(limit int) string {
	var b strings.Builder
	for _, line := range codemode.Lines(f.fn.Description) {
		b.WriteString("// " + line + "\n")
	}
	if name := codexapi.QualifiedName(f.namespace, f.fn.Name); strings.ReplaceAll(name, ".", "__") != f.name {
		// so that the model knows it from the words of the user, or of a file
		fmt.Fprintf(&b, "// Its name elsewhere: %s\n", name)
	}
	in, whole := f.takes(limit)
	out, all := "string", true
	if f.fn.Type == codexapi.ToolSearchTool {
		// Its parameter says so too, further in. There, gpt-6-luna missed it.
		b.WriteString("// Only words are matched, not meanings: write the query in the language of the sources, one need at a time.\n")
		out = "{ tools: { name: string; description: string }[]; note?: string }"
	} else if len(f.fn.OutputSchema) > 0 {
		out, all = codemode.Fit(f.fn.OutputSchema, limit)
	}
	if !whole || !all {
		b.WriteString("// (cut short to fit")
		if limit < maxDoc {
			b.WriteString(": the whole is in ALL_TOOLS")
		}
		b.WriteString(")\n")
	}
	if g := f.fn.Format; g != nil {
		// Called by the model itself, the server holds it to the grammar.
		// Nobody holds a script to anything.
		fmt.Fprintf(&b, "// What it takes, as a %s grammar:\n", g.Syntax)
		for _, line := range codemode.Lines(g.Definition) {
			b.WriteString("//   " + line + "\n")
		}
	}
	fmt.Fprintf(&b, "tools.%s(%s): %s", f.name, in, out)
	return b.String()
}

// takes is what is between the brackets of a call to f. The type is made
// from the whole schema, if the request had only a copy of it cut down to
// fit: as a type, more of it fits.
func (f scriptFn) takes(limit int) (args string, whole bool) {
	if f.fn.Type == "custom" {
		return "input: string", true
	}
	schema := f.fn.Parameters
	if len(f.fn.FullParameters) > 0 {
		schema = f.fn.FullParameters
	}
	var s struct {
		Properties map[string]json.RawMessage
		Required   []string
		More       any `json:"additionalProperties"`
	}
	if json.Unmarshal(schema, &s) == nil && len(s.Properties) == 0 && (s.More == nil || s.More == false) {
		return "", true
	}
	t, whole := codemode.Fit(schema, limit)
	if len(s.Required) == 0 {
		return "args?: " + t, whole
	}
	return "args: " + t, whole
}

// found is what tool_search gives a script: the tools of r, as ALL_TOOLS has
// them, under the names they have among fns. In the history a search answers
// with JSON schemas, for the server to make tools of; a script only shows
// them to the model. Codex's does the same
// (ToolSearchOutput::code_mode_result).
//
// The item in the history has no place for words; a script's result has.
// Asked in Chinese, gpt-6-luna searched in Chinese among tools described in
// English, both times it was tried, and read []: the note says why that is,
// and what else to try.
func found(r codexapi.Result, fns []scriptFn) any {
	type tool struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	tools, note := []tool{}, ""
	if len(r.Tools) == 0 {
		note = r.Text + ". Only words are matched: use the words, and the language, of the sources, or filter ALL_TOOLS."
	}
	for _, f := range scriptable(r.Tools, nil) {
		i := slices.IndexFunc(fns, func(have scriptFn) bool { return have.namespace == f.namespace && have.fn.Name == f.fn.Name })
		if i >= 0 {
			tools = append(tools, tool{fns[i].name, fns[i].doc(maxListed)})
		}
	}
	return struct {
		Tools []tool `json:"tools"`
		Note  string `json:"note,omitempty"`
	}{tools, note}
}

// called finds the calls in a script: tools.name(, tools.name?.(
var called = regexp.MustCompile(`\btools\.([A-Za-z_$][\w$]*)\s*(?:\?\.\s*)?\(`)

// missing says which tools the script source calls that are not among fns,
// and what there is like them. The engine says only that something has no
// such member; and a script may catch that, and go on. "": none.
//
// Called by the model itself, a name that is not there gets "unknown tool".
func missing(source string, fns []scriptFn) string {
	var said []string
	var index *toolsearch.Index
	for _, m := range called.FindAllStringSubmatch(source, -1) {
		name := m[1]
		line := "There is no tools." + name + "."
		if slices.ContainsFunc(fns, func(f scriptFn) bool { return f.name == name }) ||
			slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, line) }) {
			continue
		}
		if index == nil {
			names := make([]codexapi.Tool, len(fns))
			for i, f := range fns {
				names[i] = codexapi.FunctionTool(f.name, f.fn.Description, nil)
			}
			index = toolsearch.New(names)
		}
		var like []string
		for _, h := range index.Search(name, 5) {
			like = append(like, "tools."+h.Name)
		}
		if like != nil {
			line += " Like it: " + strings.Join(like, ", ") + "."
		}
		if said = append(said, line); len(said) == 5 {
			break
		}
	}
	return strings.Join(said, "\n")
}

// Doc is how a script calls a tool that the model has to look for: what a search tells it.
type Doc struct {
	Name   string // in a script: shop__get_order
	Itself string // where the model calls it by itself: shop.get_order
	Text   string
}

// Docs are those of later, of which exec's description has nothing, beside ts, what the
// model's request has. In a history of scripts there is no record of a tool that was
// found, as there is of one that tool_search gave the model itself: what a script printed
// is words among words. So who wants to keep it makes it anew, as it is now. Lesson 100.
func Docs(ts, later []codexapi.Tool) (docs []Doc) {
	for _, f := range scriptable(ts, later) {
		if f.later {
			docs = append(docs, Doc{f.name, codexapi.QualifiedName(f.namespace, f.fn.Name), f.doc(maxListed)})
		}
	}
	return docs
}

// Called are the names of the tools that script calls, as it calls them, in order. Those
// it works out (tools[name](…)), nobody sees in it.
func Called(script string) (names []string) {
	for _, m := range called.FindAllStringSubmatch(script, -1) {
		names = append(names, m[1])
	}
	return names
}
