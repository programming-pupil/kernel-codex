package jsonschema_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// normalized is what Normalize makes of schema, or the test fails.
func normalized(t *testing.T, schema string) (string, []jsonschema.Change) {
	t.Helper()
	out, changes, err := jsonschema.Normalize(json.RawMessage(schema))
	if err != nil {
		t.Fatalf("Normalize(%s): %v", schema, err)
	}
	return string(out), changes
}

// TestNormalizeAsCodex: the cases of Codex's tests of
// parse_tool_input_schema (tools/src/json_schema_tests.rs), each put at a
// property of a root object, since kcodex's root is always one. What
// comes out is what Codex's comes out as, byte for byte: the same keys in
// the same order.
func TestNormalizeAsCodex(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"a schema without hints is {}",
			`{"description":"Ticket identifier","title":"Ticket ID"}`, `{}`},
		{"properties make an object",
			`{"properties":{"query":{"description":"search query"}}}`,
			`{"type":"object","properties":{"query":{}}}`},
		{"integer stays integer",
			`{"type":"integer"}`, `{"type":"integer"}`},
		{"additionalProperties is a schema too",
			`{"type":"object","additionalProperties":{"required":["value"],"properties":{"value":{"anyOf":[{"type":"string"},{"type":"number"}]}}}}`,
			`{"type":"object","properties":{},"additionalProperties":{"type":"object","properties":{"value":{"anyOf":[{"type":"string"},{"type":"number"}]}},"required":["value"]}}`},
		{"additionalProperties alone makes an object",
			`{"additionalProperties":false}`,
			`{"type":"object","properties":{},"additionalProperties":false}`},
		{"minimum makes a number",
			`{"minimum":1,"maximum":10}`, `{"type":"number"}`},
		{"multipleOf makes a number",
			`{"multipleOf":5}`, `{"type":"number"}`},
		{"format makes a string",
			`{"format":"date-time"}`, `{"type":"string"}`},
		{"a string enum makes a string",
			`{"enum":["fast","slow"]}`, `{"type":"string","enum":["fast","slow"]}`},
		{"const is an enum of one",
			`{"const":"tagged"}`, `{"type":"string","enum":["tagged"]}`},
		{"a nullable object gets properties",
			`{"type":["object","null"]}`, `{"type":["object","null"],"properties":{}}`},
		{"type unions stay unions",
			`{"type":["string","number"]}`, `{"type":["string","number"]}`},
		{"anyOf is kept, without a type",
			`{"anyOf":[{"type":"string"},{"type":"null"}],"description":"Optional."}`,
			`{"description":"Optional.","anyOf":[{"type":"string"},{"type":"null"}]}`},
		{"oneOf and allOf too",
			`{"oneOf":[{"type":"string"},{"properties":{"id":{"type":"string"}}}]}`,
			`{"oneOf":[{"type":"string"},{"type":"object","properties":{"id":{"type":"string"}}}]}`},
		{"$ref is kept, without a type",
			`{"$ref":"#/$defs/User","description":"Who."}`, `{"$ref":"#/$defs/User","description":"Who."}`},
		{"keywords outside the subset go",
			`{"type":"string","pattern":"^[0-9]+$","minLength":1,"examples":["12"],"default":"0"}`, `{"type":"string"}`},
		{"the subset's own keywords stay, in Codex's order",
			`{"minItems":1,"items":{"type":"string"},"description":"Tags.","type":"array"}`,
			`{"type":"array","description":"Tags.","items":{"type":"string"},"minItems":1}`},
		{"{} stays {}",
			`{}`, `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := normalized(t, `{"type":"object","properties":{"x":`+tc.in+`}}`)
			want := `{"type":"object","properties":{"x":` + tc.want + `}}`
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// TestNormalizeOnlyLetsMoreThrough: where Codex's rules would make a
// schema take less than it did, kcodex's take more, and arguments that
// fit the schema as written still fit the normalized one. Codex's own
// results are in the comments.
func TestNormalizeOnlyLetsMoreThrough(t *testing.T) {
	for _, tc := range []struct{ name, in, want, args string }{
		// Codex: {"type":"string"}
		{"true as a schema", `true`, `{}`, `12`},
		{"false as a schema", `false`, `{}`, `"x"`},
		// Codex: "items":{"type":"string"}, both
		{"an array without items", `{"type":"array"}`, `{"type":"array","items":{}}`, `[1,{"a":2}]`},
		{"prefixItems without items", `{"prefixItems":[{"type":"string"}]}`, `{"type":"array","items":{}}`, `["a",1]`},
		// Codex: {"type":"string","enum":[1,2,3]}
		{"an enum of numbers", `{"enum":[1,2,3]}`, `{"enum":[1,2,3]}`, `2`},
		{"an enum of objects", `{"enum":[{"id":1},{"id":2}]}`, `{"enum":[{"id":1},{"id":2}]}`, `{"id":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := `{"type":"object","properties":{"x":` + tc.in + `}}`
			got, _ := normalized(t, in)
			want := `{"type":"object","properties":{"x":` + tc.want + `}}`
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
			args := `{"x":` + tc.args + `}`
			if tc.in != "false" { // false takes nothing as written
				if err := jsonschema.Validate(json.RawMessage(in), json.RawMessage(args)); err != nil {
					t.Fatalf("the test's arguments do not fit the schema as written: %v", err)
				}
			}
			if err := jsonschema.Validate(json.RawMessage(got), json.RawMessage(args)); err != nil {
				t.Errorf("arguments the schema as written takes do not fit the normalized one:\n%v", err)
			}
		})
	}
}

// TestNormalizeRoot: the root is always an object. Without properties,
// or with null for them, it gets {} (Codex does that to every MCP tool's
// schema); with nothing at all, it is still an object; a root that can
// only be null, or is not an object, is refused.
func TestNormalizeRoot(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`{"type":"object"}`, `{"type":"object","properties":{}}`},
		{`{"type":"object","properties":null}`, `{"type":"object","properties":{}}`},
		{`{}`, `{"type":"object","properties":{}}`},
		{`{"title":"no arguments"}`, `{"type":"object","properties":{}}`},
		{`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"],"additionalProperties":false}`,
			`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"],"additionalProperties":false}`},
	} {
		if got, _ := normalized(t, tc.in); got != tc.want {
			t.Errorf("Normalize(%s)\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{`{"type":"null"}`, "must not be just null"},
		{`true`, "must be an object, not boolean"},
		{`[]`, "must be an object, not array"},
		{`{"type":`, "not JSON"},
	} {
		_, _, err := jsonschema.Normalize(json.RawMessage(tc.in))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Normalize(%s) = %v, want an error with %q", tc.in, err, tc.want)
		}
	}
}

// TestNormalizeSaysWhat: each change is said, at its place in the schema
// as it came.
func TestNormalizeSaysWhat(t *testing.T) {
	_, changes := normalized(t, `{"title":"t","properties":{
		"a":true,
		"b":{"const":1},
		"c":{"type":"strin"},
		"d":{"description":7,"type":"string"},
		"e":{"type":"array","items":[{"type":"string"}]},
		"f":{"properties":{"x":{"type":"string"}}}}}`)
	var got []string
	for _, c := range changes {
		got = append(got, c.String())
	}
	want := []string{
		"/properties/a: true as a schema: {}",
		"/properties/b/const: const: enum of one value",
		"/properties/b: an enum not all strings: no type",
		`/properties/c/type: not a type: "strin"`,
		"/properties/c: nothing to go on: {}",
		"/properties/d/description: number, not a string: dropped",
		"/properties/e/items: array where a schema goes: {}",
		"/properties/f: no type: object, it has properties, required or additionalProperties",
		"/: dropped title",
		"/: no type: object, it has properties, required or additionalProperties",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestNormalizeTwice: a normalized schema normalizes to itself, with
// nothing to say.
func TestNormalizeTwice(t *testing.T) {
	once, _ := normalized(t, `{"properties":{"a":{"const":"x"},"b":{"type":"array"},"c":{"format":"uri","title":"C"},"d":{"anyOf":[true,{"minimum":0}]}}}`)
	twice, changes := normalized(t, once)
	if twice != once || len(changes) != 0 {
		t.Errorf("once  %s\ntwice %s\nchanges %v", once, twice, changes)
	}
}

// TestSize counts bytes as Normalize writes them: compact UTF-8, so a
// Chinese character is three, and < is one, not \u003c as encoding/json
// would write it.
func TestSize(t *testing.T) {
	for _, tc := range []struct {
		schema string
		want   int
	}{
		{`{"type":"object","properties":{}}`, 33},
		{`{ "properties": {}, "type": "object" }`, 33},
		{`{"type":"string","description":"城市"}`, 40},
		{`{"type":"string","description":"a<b"}`, 37},
	} {
		if got := jsonschema.Size(json.RawMessage(tc.schema)); got != tc.want {
			t.Errorf("Size(%s) = %d, want %d", tc.schema, got, tc.want)
		}
	}
}
