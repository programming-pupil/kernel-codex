package jsonschema_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// TestPruneDefinitions: the cases of Codex's tests of
// prune_unreachable_definitions (tools/src/json_schema_tests.rs). The
// definitions something refers to stay, wherever the $ref is; the others
// go; what Codex keeps, kcodex keeps.
func TestPruneDefinitions(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"one used, one not",
			`{"type":"object","properties":{"user":{"$ref":"#/$defs/User"}},"$defs":{"User":{"type":"string"},"Unused":{"type":"boolean"}}}`,
			`{"type":"object","properties":{"user":{"$ref":"#/$defs/User"}},"$defs":{"User":{"type":"string"}}}`},
		{"a property named $defs is a property",
			`{"type":"object","properties":{"$defs":{"$ref":"#/$defs/User"}},"$defs":{"User":{"type":"string"},"Unused":{"type":"boolean"}}}`,
			`{"type":"object","properties":{"$defs":{"$ref":"#/$defs/User"}},"$defs":{"User":{"type":"string"}}}`},
		{"refs in items, additionalProperties and anyOf",
			`{"type":"object","properties":{"list":{"type":"array","items":{"$ref":"#/$defs/Item"}},"map":{"type":"object","additionalProperties":{"$ref":"#/$defs/Extra"}},"choice":{"anyOf":[{"$ref":"#/$defs/Choice"},{"type":"string"}]}},"$defs":{"Item":{"type":"string"},"Extra":{"type":"integer"},"Choice":{"type":"boolean"},"Unused":{"type":"null"}}}`,
			`{"type":"object","properties":{"choice":{"anyOf":[{"$ref":"#/$defs/Choice"},{"type":"string"}]},"list":{"type":"array","items":{"$ref":"#/$defs/Item"}},"map":{"type":"object","properties":{},"additionalProperties":{"$ref":"#/$defs/Extra"}}},"$defs":{"Choice":{"type":"boolean"},"Extra":{"type":"integer"},"Item":{"type":"string"}}}`},
		{"a definition another one uses",
			`{"type":"object","properties":{"event":{"$ref":"#/definitions/Event"}},"definitions":{"Event":{"type":"object","properties":{"start":{"$ref":"#/definitions/DateTime"}}},"DateTime":{"type":"string"},"Unused":{"type":"string"}}}`,
			`{"type":"object","properties":{"event":{"$ref":"#/definitions/Event"}},"definitions":{"DateTime":{"type":"string"},"Event":{"type":"object","properties":{"start":{"$ref":"#/definitions/DateTime"}}}}}`},
		{"a definition that refers to itself",
			`{"type":"object","properties":{"node":{"$ref":"#/$defs/Node"}},"$defs":{"Node":{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"}}}}}`,
			`{"type":"object","properties":{"node":{"$ref":"#/$defs/Node"}},"$defs":{"Node":{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"}}}}}`},
		{"one that refers to itself and nothing else does",
			`{"type":"object","properties":{},"$defs":{"Node":{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"}}}}}`,
			`{"type":"object","properties":{}}`},
		{"a $ref into a definition keeps all of it",
			`{"type":"object","properties":{"id":{"$ref":"#/$defs/Message/properties/id"}},"$defs":{"Message":{"type":"object","properties":{"id":{"type":"string"}}},"Unused":{"type":"string"}}}`,
			`{"type":"object","properties":{"id":{"$ref":"#/$defs/Message/properties/id"}},"$defs":{"Message":{"type":"object","properties":{"id":{"type":"string"}}}}}`},
		{"a percent-encoded name",
			`{"type":"object","properties":{"page":{"$ref":"#/$defs/Page%20Ref"},"slash":{"$ref":"#/$defs/a~1b"}},"$defs":{"Page Ref":{"type":"string"},"a/b":{"type":"string"},"Unused":{"type":"string"}}}`,
			`{"type":"object","properties":{"page":{"$ref":"#/$defs/Page%20Ref"},"slash":{"$ref":"#/$defs/a~1b"}},"$defs":{"Page Ref":{"type":"string"},"a/b":{"type":"string"}}}`},
		{"a $ref to nothing and one to a URL stay",
			`{"type":"object","properties":{"missing":{"$ref":"#/$defs/Missing"},"remote":{"$ref":"https://example.com/schema.json"}},"$defs":{"Unused":{"type":"string"}}}`,
			`{"type":"object","properties":{"missing":{"$ref":"#/$defs/Missing"},"remote":{"$ref":"https://example.com/schema.json"}}}`},
		{"a table that is not an object goes",
			`{"type":"object","properties":{"user":{"$ref":"#/$defs/User"}},"$defs":["not","an","object"]}`,
			`{"type":"object","properties":{"user":{"$ref":"#/$defs/User"}}}`},
		{"a $ref in an enum's value is data, but kept inside a definition",
			`{"type":"object","properties":{"x":{"$ref":"#/$defs/A"},"y":{"enum":[{"$ref":"#/$defs/C"}]}},"$defs":{"A":{"enum":[{"$ref":"#/$defs/B"}]},"B":{"type":"string"},"C":{"type":"string"}}}`,
			`{"type":"object","properties":{"x":{"$ref":"#/$defs/A"},"y":{"enum":[{"$ref":"#/$defs/C"}]}},"$defs":{"A":{"enum":[{"$ref":"#/$defs/B"}]},"B":{"type":"string"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := normalized(t, tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

// TestPruneSaysWhich: each definition dropped is said.
func TestPruneSaysWhich(t *testing.T) {
	_, changes := normalized(t, `{"type":"object","properties":{"u":{"$ref":"#/$defs/User"}},"$defs":{"User":{"type":"string"},"Big":{"type":"object","properties":{}}},"definitions":{"Old":{"type":"string"}}}`)
	var got []string
	for _, c := range changes {
		got = append(got, c.String())
	}
	want := "/$defs/Big: nothing refers to it: dropped\n/definitions/Old: nothing refers to it: dropped"
	if strings.Join(got, "\n") != want {
		t.Errorf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}
}

// TestValidateFollowsPointers: since lesson 48, Validate follows a $ref
// to anywhere in the schema, percent-encoded or not, as the schemas from
// elsewhere write them.
func TestValidateFollowsPointers(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{
		"id":{"$ref":"#/$defs/Message/properties/id"},
		"page":{"$ref":"#/$defs/Page%20Ref"},
		"first":{"$ref":"#/$defs/Pair/items/0"}},
		"$defs":{"Message":{"type":"object","properties":{"id":{"type":"string"}}},
		"Page Ref":{"type":"string"},
		"Pair":{"items":[{"type":"integer"}]}}}`)
	if err := jsonschema.Validate(schema, json.RawMessage(`{"id":"m1","page":"p1","first":1}`)); err != nil {
		t.Errorf("Validate: %v", err)
	}
	err := jsonschema.Validate(schema, json.RawMessage(`{"id":1,"page":2,"first":"x"}`))
	want := "/first: want integer, got string\n/id: want string, got number\n/page: want string, got number"
	if err == nil || err.Error() != want {
		t.Errorf("Validate = %v\nwant %s", err, want)
	}
}
