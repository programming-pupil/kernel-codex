package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDebugSchema: a small schema, its size at each step and what
// normalizing changed; the schema sent.
func TestDebugSchema(t *testing.T) {
	file := filepath.Join(t.TempDir(), "search.json")
	schema := `{"title": "search", "properties": {"q": {"type": "string", "format": "uri"},
		"n": {"const": 10}, "tags": {"type": "array"}}}`
	if err := os.WriteFile(file, []byte(schema), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "schema", "-v", file}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	want := `search
  as written              111 bytes
  normalized              107 bytes  (6 changes)
      /properties/n/const: const: enum of one value
      /properties/n: an enum not all strings: no type
      /properties/q: dropped format
      /properties/tags: an array without items: {}
      /: dropped title
      /: no type: object, it has properties, required or additionalProperties
  sent                    107 bytes  budget 5000
{"type":"object","properties":{"n":{"enum":[10]},"q":{"type":"string"},"tags":{"type":"array","items":{}}}}
`
	if stdout.String() != want {
		t.Errorf("stdout is\n%s\nwant\n%s", stdout.String(), want)
	}
}

// TestDebugSchemaTools: a list of tools, as Codex's fixtures keep them;
// the Notion page that only the definitions pass brings under 5,000
// bytes; under a smaller budget, all four passes, still over it.
func TestDebugSchemaTools(t *testing.T) {
	file := "../../tools/jsonschema/testdata/json_schema_policy/oversized_notion_create_page_input_schema.json"
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "schema", file}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	for _, s := range []string{"create_page\n",
		"  as written            14018 bytes\n",
		"  normalized             9365 bytes  (64 changes)\n",
		"  descriptions           6845 bytes  (27 taken out)\n",
		"  definitions             343 bytes  (14 taken out)\n",
		"  sent                    343 bytes  budget 5000\n"} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
		}
	}

	stdout.Reset()
	if code := run([]string{"debug", "schema", "-budget", "100", file}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	if s := "  sent                    343 bytes  over the budget of 100: no pass could do more\n"; !strings.Contains(stdout.String(), s) {
		t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
	}
	if n := strings.Count(stdout.String(), "taken out"); n != 4 {
		t.Errorf("%d passes, want 4:\n%s", n, stdout.String())
	}

	stdout.Reset()
	if code := run([]string{"debug", "schema", "-budget", "-1", file}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	if s := "  sent                   9365 bytes  not compacted\n"; !strings.Contains(stdout.String(), s) {
		t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
	}
}

// TestDebugSchemaRefused: a schema no tool can take says why, and the
// exit code is 1; one that is not JSON, the same.
func TestDebugSchemaRefused(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct{ name, schema, out string }{
		{"null.json", `{"type": "null"}`, "  refused: "},
		{"array.json", `[1, 2]`, ""},
		{"broken.json", `{"type": `, ""},
	} {
		file := filepath.Join(dir, c.name)
		if err := os.WriteFile(file, []byte(c.schema), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"debug", "schema", file}, &stdout, &stderr); code != 1 {
			t.Errorf("%s: exit code %d, want 1", c.name, code)
		}
		if !strings.Contains(stdout.String(), c.out) || stdout.Len()+stderr.Len() == 0 {
			t.Errorf("%s: says nothing of why:\nstdout %s\nstderr %s", c.name, stdout.String(), stderr.String())
		}
		t.Logf("%s:\n%s%s", c.name, stdout.String(), stderr.String())
	}
}
