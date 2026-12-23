package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// Lesson 48: what a schema someone else wrote becomes.

const debugSchemaUsage = `Usage: kcodex debug schema [-budget n] [-v] FILE
  FILE is a tool's JSON Schema, or a list of tools as an MCP server's
  tools/list gives them ({"tools": [{"name", "inputSchema"}...]}; input_schema
  too); - reads it from stdin. For each schema: its size as written, after
  normalizing, after each pass of compacting it to the budget, and the
  schema sent.
  -budget n  bytes a schema may take before it is compacted (0, the
             default: 5000; below 0, it is not compacted)
  -v         say what each step changed
`

// runDebugSchema shows what kcodex makes of a schema from elsewhere
// before it sends it: the steps of tools.PrepareSchema, with their sizes.
func runDebugSchema(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug schema", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugSchemaUsage) }
	budget := fs.Int("budget", 0, "bytes a schema may take before it is compacted")
	verbose := fs.Bool("v", false, "say what each step changed")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	var data []byte
	var err error
	if name := fs.Arg(0); name == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(name)
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	schemas, err := schemasIn(data, strings.TrimSuffix(filepath.Base(fs.Arg(0)), ".json"))
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	code := 0
	for _, s := range schemas {
		if !showSchema(stdout, s.name, s.schema, *budget, *verbose) {
			code = 1
		}
	}
	return code
}

type namedSchema struct {
	name   string
	schema json.RawMessage
}

// schemasIn reads a schema, or a list of tools with theirs.
func schemasIn(data []byte, name string) ([]namedSchema, error) {
	var list struct {
		Tools []struct {
			Name             string          `json:"name"`
			InputSchema      json.RawMessage `json:"inputSchema"`
			InputSchemaSnake json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("not JSON")
	}
	if json.Unmarshal(data, &list) != nil || list.Tools == nil {
		return []namedSchema{{name, data}}, nil
	}
	var out []namedSchema
	for _, t := range list.Tools {
		schema := t.InputSchema
		if schema == nil {
			schema = t.InputSchemaSnake
		}
		out = append(out, namedSchema{t.Name, schema})
	}
	return out, nil
}

// showSchema prints one schema's steps; false if it is refused.
func showSchema(w io.Writer, name string, schema json.RawMessage, budget int, verbose bool) bool {
	var compact bytes.Buffer
	if json.Compact(&compact, schema) != nil {
		compact.Write(schema)
	}
	fmt.Fprintf(w, "%s\n", name)
	row := func(step string, size int, note string) {
		line := fmt.Sprintf("  %-20s %6d bytes  %s", step, size, note) // the longest step: "anyOf, oneOf, allOf"
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
	row("as written", compact.Len(), "")
	s, err := tools.PrepareSchema(schema, budget)
	if err != nil {
		fmt.Fprintf(w, "  refused: %v\n", err)
		return false
	}
	row("normalized", len(s.Full), count(len(s.Changes), "change"))
	if verbose {
		printChanges(w, s.Changes)
	}
	for _, p := range s.Passes {
		row(p.Name, p.After, count(len(p.Changes), "taken out"))
		if verbose {
			printChanges(w, p.Changes)
		}
	}
	budget = cmp.Or(budget, jsonschema.DefaultBudget)
	switch {
	case budget < 0:
		row("sent", len(s.Sent), "not compacted")
	case len(s.Sent) > budget:
		row("sent", len(s.Sent), fmt.Sprintf("over the budget of %d: no pass could do more", budget))
	default:
		row("sent", len(s.Sent), fmt.Sprintf("budget %d", budget))
	}
	fmt.Fprintf(w, "%s\n", s.Sent)
	return true
}

func count(n int, what string) string {
	if what == "change" && n != 1 {
		what = "changes"
	}
	return fmt.Sprintf("(%d %s)", n, what)
}

func printChanges(w io.Writer, changes []jsonschema.Change) {
	for _, c := range changes {
		fmt.Fprintf(w, "      %s\n", c)
	}
}
