package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/toolsearch"
)

// Lesson 65: tool_search, for kcodex debug.

// searchedFor is what call it, a tool_search_call, looks for, in the
// model's words, on one line; its arguments, if they are not what the
// tool asks for.
func searchedFor(it codexapi.Item) string {
	var args struct{ Query string }
	if json.Unmarshal([]byte(it.Arguments), &args) != nil || strings.TrimSpace(args.Query) == "" {
		return strings.Join(strings.Fields(harmless(it.Arguments)), " ")
	}
	return fmt.Sprintf("%q", strings.Join(strings.Fields(harmless(args.Query)), " "))
}

const debugToolSearchUsage = `Usage: kcodex debug tool-search [-n limit] [-v] FILE [QUERY]...

What tool_search finds for each QUERY among the tools in FILE: a JSON array
of tools as the Responses API takes them, functions and namespaces of
functions, or an object with it under "tools". For whoever writes tools: a
tool that is not found by what people call it is not used.
Without a QUERY, what the model is told of the tools it does not have: by
tool_search, in every request, and in the conversation.
-n finds at most limit tools (default 8, at most 20, as for the model).
-v says which words of the query were looked for.
`

// runDebugToolSearch searches a file of tools. No model is asked: the
// search is kcodex's own.
func runDebugToolSearch(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug tool-search", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugToolSearchUsage) }
	limit := fs.Int("n", toolsearch.DefaultLimit, "at most this many tools")
	verbose := fs.Bool("v", false, "say which words were looked for")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 || *limit < 1 || *limit > toolsearch.MaxLimit {
		fs.Usage()
		return 2
	}
	ts, err := readTools(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	x := toolsearch.New(ts)
	if fs.NArg() == 1 {
		t := toolsearch.Finder()
		said := fragment.New(fragment.Tools, toolsearch.Sources(ts).Say(nil)).Content[0].Text
		fmt.Fprintf(stdout, "%s: %s bytes in every request, for the %s bytes of %s\n\n%s\n\n", t.Name,
			thousands(toolSize(t)), thousands(toolsearch.Size(ts)), plural(x.Len(), "tool"), t.Description)
		fmt.Fprintf(stdout, "in the conversation, and again when it is another: %s bytes\n\n%s\n", thousands(len(said)), said)
		return 0
	}
	for i, q := range fs.Args()[1:] {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		hits := x.Search(q, *limit)
		fmt.Fprintf(stdout, "%q: %d of %s, %s bytes\n", q, len(hits), plural(x.Len(), "tool"), thousands(toolsearch.Size(toolsearch.Tools(hits))))
		if *verbose {
			fmt.Fprintf(stdout, "  looked for: %s\n", strings.Join(toolsearch.Words(q), " "))
		}
		for n, h := range hits {
			by := fmt.Sprintf("%.2f", h.Score)
			if h.Named {
				by = "by name"
			}
			fmt.Fprintf(stdout, "%3d  %-7s  %s\n", n+1, by, h.Name)
		}
	}
	return 0
}

// readTools reads the tools in the file at path, and holds them to what a
// session would (tools.Check).
func readTools(path string) ([]codexapi.Tool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ts []codexapi.Tool
	if err := json.Unmarshal(b, &ts); err != nil {
		var in struct{ Tools []codexapi.Tool }
		if json.Unmarshal(b, &in) != nil || in.Tools == nil {
			return nil, fmt.Errorf("%s: want a JSON array of tools: %w", path, err)
		}
		ts = in.Tools
	}
	for _, t := range ts {
		fns := t.Tools
		if t.Type != "namespace" {
			fns = []codexapi.Tool{t}
		}
		for _, fn := range fns {
			if err := tools.Check(fn); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	return ts, nil
}
