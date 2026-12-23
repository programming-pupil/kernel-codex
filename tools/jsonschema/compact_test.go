package jsonschema_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// compacted is what Normalize and then Compact make of schema.
func compacted(t *testing.T, schema string, budget int) (string, []jsonschema.Pass) {
	t.Helper()
	n, _ := normalized(t, schema)
	out, passes, err := jsonschema.Compact(json.RawMessage(n), budget)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	return string(out), passes
}

func names(passes []jsonschema.Pass) string {
	var s []string
	for _, p := range passes {
		s = append(s, p.Name)
	}
	return strings.Join(s, ", ")
}

func x(n int) string { return strings.Repeat("x", n) }

// TestCompactAsCodex: the cases of Codex's tests of
// compact_large_tool_schema (tools/src/json_schema_tests.rs), with its
// budget, 5000 bytes. A pass runs only when the ones before it left the
// schema over budget.
func TestCompactAsCodex(t *testing.T) {
	for _, tc := range []struct{ name, in, want, passes string }{
		{"descriptions are enough",
			`{"type":"object","description":"` + x(5500) + `","properties":{"metadata":{"$ref":"#/$defs/metadata"}},"$defs":{"metadata":{"type":"string","description":"Metadata value"}}}`,
			`{"type":"object","properties":{"metadata":{"$ref":"#/$defs/metadata"}},"$defs":{"metadata":{"type":"string"}}}`,
			"descriptions"},
		{"what Normalize drops does not count",
			`{"type":"object","properties":{"event":{"type":"object","title":"Calendar event","properties":{"recurrence":{"type":"object","examples":[{"payload":"` + x(5500) + `"}],"properties":{"pattern":{"type":"string","title":"Recurrence pattern"}}}}}}}`,
			`{"type":"object","properties":{"event":{"type":"object","properties":{"recurrence":{"type":"object","properties":{"pattern":{"type":"string"}}}}}}}`,
			""},
		{"the definitions go when descriptions are not enough, and no more",
			`{"type":"object","description":"` + x(5500) + `","properties":{"event":{"type":"object","description":"Calendar event","properties":{"recurrence":{"type":"object","description":"Recurrence settings","properties":{"pattern":{"type":"string","description":"Recurrence pattern"}}}}},"metadata":{"$ref":"#/$defs/metadata"}},"$defs":{"metadata":{"type":"object","description":"metadata object","properties":{` + manyStrings(300) + `}}}}`,
			`{"type":"object","properties":{"event":{"type":"object","properties":{"recurrence":{"type":"object","properties":{"pattern":{"type":"string"}}}}},"metadata":{}}}`,
			"descriptions, definitions"},
		{"a property called description stays",
			`{"type":"object","description":"` + x(5500) + `","properties":{"description":{"type":"string","description":"User-facing description value"},"metadata":{"type":"object","description":"Metadata object","properties":{"label":{"type":"string","description":"Metadata label"}}},"tags":{"type":"array","description":"Tag list","items":{"type":"string","description":"Tag value"}},"extras":{"type":"object","additionalProperties":{"type":"string","description":"Extra value"}},"choice":{"description":"Choice value","anyOf":[{"type":"string","description":"String choice"},{"type":"number","description":"Number choice"}]}}}`,
			`{"type":"object","properties":{"choice":{"anyOf":[{"type":"string"},{"type":"number"}]},"description":{"type":"string"},"extras":{"type":"object","properties":{},"additionalProperties":{"type":"string"}},"metadata":{"type":"object","properties":{"label":{"type":"string"}}},"tags":{"type":"array","items":{"type":"string"}}}}`,
			"descriptions"},
		{"one anyOf choice is still a choice",
			`{"type":"object","properties":{"choice":{"anyOf":[{"type":"string","enum":["` + x(5500) + `"]}]}}}`,
			`{"type":"object","properties":{"choice":{}}}`,
			"descriptions, definitions, deep schemas, anyOf, oneOf, allOf"},
		// Codex's has "type":"string" too (Lesson 48, step 1).
		{"an enum's values are data",
			`{"type":"object","description":"` + x(5500) + `","properties":{"choice":{"enum":[{"description":"first literal","id":1},{"description":"second literal","id":2}]}}}`,
			`{"type":"object","properties":{"choice":{"enum":[{"description":"first literal","id":1},{"description":"second literal","id":2}]}}}`,
			"descriptions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, passes := compacted(t, tc.in, jsonschema.DefaultBudget)
			if got != tc.want {
				t.Errorf("got  %.300s\nwant %.300s", got, tc.want)
			}
			if names(passes) != tc.passes {
				t.Errorf("passes %q, want %q", names(passes), tc.passes)
			}
		})
	}
	for _, k := range []string{"anyOf", "oneOf", "allOf"} {
		big := fmt.Sprintf(`{"type":"object","properties":{"choice":{%q:[{"type":"string","enum":[%q]},{"type":"string","enum":[%q]},{"type":"string","enum":[%q]}]}}}`,
			k, strings.Repeat("first ", 400), strings.Repeat("second ", 400), strings.Repeat("third ", 400))
		if got, _ := compacted(t, big, jsonschema.DefaultBudget); got != `{"type":"object","properties":{"choice":{}}}` {
			t.Errorf("%s: got %.200s", k, got)
		}
	}
}

func manyStrings(n int) string {
	var s []string
	for i := range n {
		s = append(s, fmt.Sprintf(`"field_%03d":{"type":"string"}`, i))
	}
	return strings.Join(s, ",")
}

// TestCompactDeep: the third pass makes {} of a schema 3 levels down that
// has schemas inside, whichever way it is inside: properties, items,
// additionalProperties, anyOf (Codex's
// collapse_deep_schema_objects_traverses_schema_children). The budget is
// the size it comes to, so the fourth pass does not run.
func TestCompactDeep(t *testing.T) {
	nested := `{"type":"object","properties":{"nested":{"type":"object","properties":{"leaf":{"type":"string"}}}}}`
	in := `{"type":"object","properties":{
		"object_parent":{"type":"object","properties":{"complex":{"type":"object","properties":{"nested":{"type":"object","properties":{"leaf":{"type":"string"}}}}},"scalar":{"type":"string"}}},
		"array_parent":{"type":"array","items":` + nested + `},
		"map_parent":{"type":"object","additionalProperties":` + nested + `},
		"union_parent":{"anyOf":[` + nested + `,{"type":"string"}]}}}`
	shallow := `{"type":"object","properties":{"nested":{}}}`
	want := `{"type":"object","properties":{` +
		`"array_parent":{"type":"array","items":` + shallow + `},` +
		`"map_parent":{"type":"object","properties":{},"additionalProperties":` + shallow + `},` +
		`"object_parent":{"type":"object","properties":{"complex":` + shallow + `,"scalar":{"type":"string"}}},` +
		`"union_parent":{"anyOf":[` + shallow + `,{"type":"string"}]}}}`
	got, passes := compacted(t, in, len(want))
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if names(passes) != "descriptions, definitions, deep schemas" {
		t.Errorf("passes %q", names(passes))
	}
	var paths []string
	for _, c := range passes[2].Changes {
		paths = append(paths, c.String())
	}
	if want := "/properties/array_parent/items/properties/nested: 3 levels down: {}\n" +
		"/properties/map_parent/additionalProperties/properties/nested: 3 levels down: {}\n" +
		"/properties/object_parent/properties/complex/properties/nested: 3 levels down: {}\n" +
		"/properties/union_parent/anyOf/0/properties/nested: 3 levels down: {}"; strings.Join(paths, "\n") != want {
		t.Errorf("changes:\n%s", strings.Join(paths, "\n"))
	}
}

// TestCompactCountsBytes: the budget is UTF-8 bytes, as Size counts them:
// one byte under and the descriptions go, at the size they stay (Codex's
// mcp_schema_max_bytes_uses_the_utf8_compaction_threshold).
func TestCompactCountsBytes(t *testing.T) {
	in := `{"type":"object","properties":{"query":{"type":"string","description":"` + strings.Repeat("parameter guidance é ", 400) + `"}},"required":["query"],"additionalProperties":false}`
	n, _ := normalized(t, in)
	size := jsonschema.Size(json.RawMessage(n))
	if got, _ := compacted(t, in, size); got != n {
		t.Errorf("at the size, it changed: %.200s", got)
	}
	if got, _ := compacted(t, in, size-1); got != `{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}` {
		t.Errorf("one under: %.200s", got)
	}
}

// TestCompactBestEffort: a schema no pass makes smaller, a thousand
// properties with nothing but a type, goes as it is, over budget (Codex's
// legacy_mcp_tool_accepts_oversized_schema). The passes still ran, and
// say they took nothing.
func TestCompactBestEffort(t *testing.T) {
	in := `{"type":"object","properties":{` + manyStrings(1024) + `}}`
	n, _ := normalized(t, in)
	got, passes := compacted(t, in, jsonschema.DefaultBudget)
	if got != n || len(got) <= jsonschema.DefaultBudget {
		t.Errorf("got %d bytes, changed: %v", len(got), got != n)
	}
	if len(passes) != 4 {
		t.Fatalf("%d passes, want 4", len(passes))
	}
	for _, p := range passes {
		if p.Before != p.After || len(p.Changes) != 0 {
			t.Errorf("%s: %d → %d, %d changes", p.Name, p.Before, p.After, len(p.Changes))
		}
	}
}

// fixture is one file of Codex's tests/fixtures/json_schema_policy:
// schemas of connectors (Slack, Google Calendar…), as their MCP servers
// write them, cut down, with what must come of them.
type fixture struct {
	Source string `json:"source"`
	Tools  []struct {
		Name              string          `json:"name"`
		InputSchema       json.RawMessage `json:"input_schema"`
		ExpectedPreserved []struct {
			Pointer string `json:"pointer"`
			Value   any    `json:"value"`
		} `json:"expected_preserved"`
		ExpectedPruned        []string `json:"expected_pruned"`
		ExpectedDroppedFields []string `json:"expected_dropped_fields"`
	} `json:"tools"`
}

func readFixture(t *testing.T, name string) fixture {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "json_schema_policy", name))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// at is the value at a JSON Pointer in v.
func at(v any, pointer string) (any, bool) {
	for _, tok := range strings.Split(pointer, "/")[1:] {
		tok = strings.NewReplacer("~1", "/", "~0", "~").Replace(tok)
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = x[tok]; !ok {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func decoded(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestConnectorSchemas: Codex's test of these files
// (tests/json_schema_policy_fixtures.rs), with its checks: an object with
// properties comes out; what must stay stays (a $ref, an enum value, a
// description); the definitions nothing uses are gone; the keywords
// outside the subset (pattern, format) are gone. They are all under
// budget, so this is Normalize's work.
func TestConnectorSchemas(t *testing.T) {
	for _, file := range []string{"slack.json", "google_calendar.json", "google_drive.json", "notion.json", "microsoft_outlook_email.json"} {
		for _, tool := range readFixture(t, file).Tools {
			t.Run(tool.Name, func(t *testing.T) {
				out, passes := compacted(t, string(tool.InputSchema), jsonschema.DefaultBudget)
				if len(passes) != 0 {
					t.Errorf("compacted: %s", names(passes))
				}
				got, in := decoded(t, out), decoded(t, string(tool.InputSchema))
				if v, _ := at(got, "/type"); v != "object" {
					t.Errorf("type %v, want object", v)
				}
				if v, _ := at(got, "/properties"); v == nil {
					t.Error("no properties")
				}
				for _, p := range tool.ExpectedPreserved {
					if v, ok := at(got, p.Pointer); !ok || fmt.Sprint(v) != fmt.Sprint(p.Value) {
						t.Errorf("%s = %v, want %v", p.Pointer, v, p.Value)
					}
				}
				for _, p := range tool.ExpectedPruned {
					if _, ok := at(got, p); ok {
						t.Errorf("%s is still there", p)
					}
				}
				for _, p := range tool.ExpectedDroppedFields {
					if _, ok := at(in, p); !ok {
						t.Errorf("%s is not in the fixture", p)
					}
					if _, ok := at(got, p); ok {
						t.Errorf("%s is still there", p)
					}
				}
			})
		}
	}
}

// TestNotionCreatePage: the big one, Notion's create_page, 14,018 bytes
// as its server writes it. Normalize takes it to 9,365 (title, $schema,
// not, format… go, and 5 of its 14 definitions, which nothing refers
// to), the first pass to 6,845, still over 5,000; the second makes the 5
// $refs to the other 9 {} and drops those 9, and 343 bytes are left: the
// names of its 7 arguments and their types. Codex's test checks the same places
// (json_schema_policy_oversized_golden_schema_triggers_compaction); the
// sizes are Codex's too, counted the way it counts.
func TestNotionCreatePage(t *testing.T) {
	tool := readFixture(t, "oversized_notion_create_page_input_schema.json").Tools[0]
	var compact bytes.Buffer
	if err := json.Compact(&compact, tool.InputSchema); err != nil {
		t.Fatal(err)
	}
	if n := compact.Len(); n != 14018 {
		t.Errorf("the fixture is %d bytes compact, want 14018", n)
	}
	n, _ := normalized(t, string(tool.InputSchema))
	if len(n) != 9365 {
		t.Errorf("normalized: %d bytes, want 9365", len(n))
	}
	out, passes := compacted(t, string(tool.InputSchema), jsonschema.DefaultBudget)
	var sizes []string
	for _, p := range passes {
		sizes = append(sizes, fmt.Sprintf("%s %d→%d", p.Name, p.Before, p.After))
	}
	if got := strings.Join(sizes, ", "); got != "descriptions 9365→6845, definitions 6845→343" {
		t.Errorf("passes: %s", got)
	}
	got := decoded(t, out)
	for _, p := range []string{"/description", "/properties/parent/description", "/$defs"} {
		if _, ok := at(got, p); ok {
			t.Errorf("%s is still there", p)
		}
	}
	for p, want := range map[string]string{
		"/properties/parent":          `{}`,
		"/properties/children/items":  `{}`,
		"/properties/markdown/type":   `"string"`,
		"/properties/properties/type": `"object"`,
		"/required":                   `["parent","properties"]`,
	} {
		v, _ := at(got, p)
		if b, _ := json.Marshal(v); string(b) != want {
			t.Errorf("%s = %s, want %s", p, b, want)
		}
	}
}
