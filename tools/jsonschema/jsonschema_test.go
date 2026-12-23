package jsonschema_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// city is the property most of these schemas have.
const city = `"city":{"type":"string","description":"城市名，比如 北京"}`

// TestStrictAsTheServerSays: the schemas lesson 47 sent with "strict": true
// to the official API, and the server's answers word for word (the
// "message" after "Invalid schema for function 'get_weather': "). Strict
// says the same thing here, before any request.
func TestStrictAsTheServerSays(t *testing.T) {
	for _, tc := range []struct{ name, schema, want string }{
		{"no additionalProperties",
			`{"type":"object","properties":{` + city + `},"required":["city"]}`,
			"At schema path /, additionalProperties must be false for a strict schema"},
		{"a property not required",
			`{"type":"object","properties":{` + city + `,"unit":{"type":"string","enum":["c","f"]}},"required":["city"],"additionalProperties":false}`,
			`At schema path /, required must include declared property "unit"`},
		{"oneOf",
			`{"type":"object","properties":{"city":{"oneOf":[{"type":"string"},{"type":"integer"}]}},"required":["city"],"additionalProperties":false}`,
			"At schema path /properties/city, oneOf is not supported for strict schemas"},
		{"no properties",
			`{"type":"object","additionalProperties":false}`,
			"At schema path /, object schema must define properties"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := jsonschema.Strict(json.RawMessage(tc.schema))
			if len(errs) != 1 || errs[0].Error() != tc.want {
				t.Errorf("Strict = %q\nwant  [%q]", errs, tc.want)
			}
		})
	}
}

// TestStrictAccepts: schemas the server took with "strict": true,
// and the ones the guide gives as examples.
func TestStrictAccepts(t *testing.T) {
	for _, schema := range []string{
		``, // no arguments: the tool has no parameters
		`{"type":"object","properties":{},"additionalProperties":false}`, // accepted without required (lesson 47)
		`{"type":"object","properties":{` + city + `},"required":["city"],"additionalProperties":false}`,
		// An optional value: required, and allowed to be null.
		`{"type":"object","properties":{"unit":{"type":["string","null"],"enum":["c","f",null]}},"required":["unit"],"additionalProperties":false}`,
		// anyOf inside, $defs and $ref (the guide's "Definitions are supported").
		`{"type":"object","properties":{"item":{"anyOf":[{"$ref":"#/$defs/user"},{"type":"null"}]}},"required":["item"],"additionalProperties":false,` +
			`"$defs":{"user":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"],"additionalProperties":false}}}`,
	} {
		if errs := jsonschema.Strict(json.RawMessage(schema)); errs != nil {
			t.Errorf("Strict(%s) = %q, want nil", schema, errs)
		}
	}
}

// TestStrictFindsAll: every problem, wherever it is, inner ones too: in an
// array's items, in anyOf, in $defs. Each comes with its path.
func TestStrictFindsAll(t *testing.T) {
	schema := `{"type":"object","properties":{
		"tags":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}},
		"when":{"anyOf":[{"type":"string"},{"type":"object","properties":{},"additionalProperties":true}]},
		"who":{"$ref":"#/$defs/user"},
		"size":{"type":"integer","allOf":[{"minimum":1}]}},
		"required":["tags","when","who","size"],"additionalProperties":false,
		"$defs":{"user":{"type":"object","properties":{"a/b":{"type":"string"}},"additionalProperties":false}}}`
	want := []string{
		"At schema path /properties/size, allOf is not supported for strict schemas",
		"At schema path /properties/tags/items, additionalProperties must be false for a strict schema",
		`At schema path /properties/tags/items, required must include declared property "name"`,
		"At schema path /properties/when/anyOf/1, additionalProperties must be false for a strict schema",
		`At schema path /$defs/user, required must include declared property "a/b"`,
	}
	var got []string
	for _, err := range jsonschema.Strict(json.RawMessage(schema)) {
		got = append(got, err.Error())
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Strict =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestStrictRoot: the root must be an object schema; a JSON that is not a
// schema at all is one error.
func TestStrictRoot(t *testing.T) {
	for schema, want := range map[string]string{
		`{"type":"string"}`: "At schema path /, the root must be an object schema",
		`{"type":"object","properties":{},"additionalProperties":false,"anyOf":[]}`: "At schema path /, the root must be an object schema, not anyOf",
		`{"type":`: "not JSON",
	} {
		errs := jsonschema.Strict(json.RawMessage(schema))
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), want) {
			t.Errorf("Strict(%s) = %q, want one error with %q", schema, errs, want)
		}
	}
}

// weather is a schema written without strict in mind: unit may be left
// out, and other properties are allowed only as numbers.
const weather = `{"type":"object","properties":{` + city + `,
	"unit":{"type":"string","enum":["c","f"]},
	"days":{"type":"integer"},
	"tags":{"type":"array","items":{"type":"string"}}},
	"required":["city"],"additionalProperties":false}`

// TestValidate: what a model may send for a schema that was not strict,
// and what Validate says of it: every problem, with where it is.
func TestValidate(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{`{"city":"北京"}`, ""},
		{`{"city":"北京","unit":"f","days":3,"tags":["a"]}`, ""},
		{`{"city":"北京","days":3.0}`, ""}, // 3.0 is an integer
		{`{"location":"北京"}`, "/: missing required property \"city\"\n/location: unexpected property (the schema has no \"location\")"},
		{`{"city":1}`, "/city: want string, got number"},
		{`{"city":"北京","unit":"k"}`, `/unit: "k" is not one of "c", "f"`},
		{`{"city":"北京","days":2.5}`, "/days: want integer, got number"},
		{`{"city":"北京","tags":["a",2]}`, "/tags/1: want string, got number"},
		{`["北京"]`, "/: want object, got array"},
		{`{"city":`, "not JSON"},
	} {
		err := jsonschema.Validate(json.RawMessage(weather), json.RawMessage(tc.args))
		got := ""
		if err != nil {
			got = err.Error()
		}
		if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("Validate(%s) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

// TestValidateKeywords: the rest of what Validate reads: anyOf, oneOf,
// allOf, const, nullable types, additionalProperties as a schema, $ref,
// and a schema that refers to itself.
func TestValidateKeywords(t *testing.T) {
	schema := `{"type":"object","properties":{
		"id":{"anyOf":[{"type":"string"},{"type":"integer"}]},
		"one":{"oneOf":[{"type":"number"},{"type":"integer"}]},
		"kind":{"const":"file"},
		"note":{"type":["string","null"]},
		"meta":{"type":"object","additionalProperties":{"type":"string"}},
		"tree":{"$ref":"#/$defs/node"}},
		"$defs":{"node":{"type":"object","properties":{"kids":{"type":"array","items":{"$ref":"#/$defs/node"}}},"additionalProperties":false}}}`
	for _, tc := range []struct{ args, want string }{
		{`{"id":"a","one":1.5,"kind":"file","note":null,"meta":{"a":"b"},"tree":{"kids":[{"kids":[]}]}}`, ""},
		{`{"id":true}`, "/id: fits none of anyOf"},
		{`{"one":2}`, "/one: fits 2 of oneOf, want exactly 1"},
		{`{"kind":"dir"}`, `/kind: want "file", got "dir"`},
		{`{"meta":{"a":1}}`, "/meta/a: want string, got number"},
		{`{"tree":{"kids":[{"leaf":1}]}}`, "/tree/kids/0/leaf: unexpected property"},
	} {
		err := jsonschema.Validate(json.RawMessage(schema), json.RawMessage(tc.args))
		got := ""
		if err != nil {
			got = err.Error()
		}
		if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("Validate(%s) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

// TestValidateErrorsAreValueErrors: each problem can be taken apart, for a
// program that wants the path rather than the text.
func TestValidateErrorsAreValueErrors(t *testing.T) {
	err := jsonschema.Validate(json.RawMessage(weather), json.RawMessage(`{"city":1}`))
	var ve *jsonschema.ValueError
	if !errors.As(err, &ve) || ve.Path != "/city" {
		t.Fatalf("Validate = %v, want a *ValueError at /city", err)
	}
	var se *jsonschema.StrictError
	if errs := jsonschema.Strict(json.RawMessage(`{"type":"object","properties":{}}`)); len(errs) != 1 || !errors.As(errs[0], &se) || se.Path != "/" {
		t.Fatalf("Strict = %v, want a *StrictError at /", errs)
	}
}
