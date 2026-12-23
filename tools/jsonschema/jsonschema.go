// Package jsonschema reads the JSON Schemas in tool definitions. Lesson 47
// starts it, with two questions:
//
//   - Strict: may this schema go out with "strict": true? The server then
//     makes the model's arguments fit the schema exactly, but takes only a
//     subset of JSON Schema, written a certain way, and refuses the whole
//     request (a 400) when one tool's schema is not. Strict answers here,
//     at startup, in the server's own words.
//   - Validate: does this JSON value fit this schema? Without strict, the
//     model's arguments only try to fit; a tool's arguments, or its output,
//     can be checked here before anyone relies on them.
//
// Lesson 48 adds the schemas someone else wrote (normalize.go, refs.go,
// compact.go): Normalize makes one into the subset kcodex sends, the way
// Codex does, and drops the definitions nothing refers to; Compact cuts
// one too big down, a pass at a time.
//
// Both walk the schema as plain JSON, so its keys keep their order. Codex
// reads tool schemas into a struct of the keywords it knows
// (tools/src/json_schema/types.rs) and drops the rest; it sends every tool
// with "strict": false and checks nothing of the kind.
package jsonschema

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A StrictError is one thing in a schema that strict mode does not take.
// Path points into the schema (a JSON Pointer, "/" for the root).
type StrictError struct {
	Path string
	Msg  string
}

// Error says it as the server does: "At schema path /properties/city,
// oneOf is not supported for strict schemas".
func (e *StrictError) Error() string { return "At schema path " + e.Path + ", " + e.Msg }

// unsupported are the keywords strict mode refuses. The structured outputs
// guide lists allOf, not, dependentRequired, dependentSchemas, if, then and
// else as "not yet supported"; oneOf is not on its list of supported
// keywords, and the server says so ("oneOf is not supported for strict
// schemas").
var unsupported = []string{"oneOf", "allOf", "not", "if", "then", "else", "dependentRequired", "dependentSchemas"}

// Strict returns everything in schema that keeps it from being sent with
// "strict": true, the outer schemas first, or nil when there is nothing. A schema that is not JSON is one error.
//
// These are the rules of the structured outputs guide, "Supported
// schemas", and what the server answered when lesson 47 sent schemas that
// broke them:
//
//   - the root is an object (a type "object" schema), not anyOf;
//   - every object lists its properties, even none ("object schema must
//     define properties");
//   - every object says "additionalProperties": false;
//   - every property is in required ("required must include declared
//     property"): a value that may be left out is written as one that may
//     be null, "type": ["string", "null"];
//   - no oneOf, allOf, not, if, then, else, dependentRequired or
//     dependentSchemas.
//
// The limits on size (10 levels of nesting, 5,000 properties, 1,000 enum
// values…) are left to the server: how it counts is not written down.
//
// nil or empty is a tool without arguments, and fine.
func Strict(schema json.RawMessage) []error {
	if len(bytes.TrimSpace(schema)) == 0 {
		return nil
	}
	root, err := decode(schema)
	if err != nil {
		return []error{err}
	}
	m, ok := root.(map[string]any)
	if !ok || !hasType(m, "object") {
		return []error{&StrictError{"/", "the root must be an object schema"}}
	}
	if _, ok := m["anyOf"]; ok {
		return []error{&StrictError{"/", "the root must be an object schema, not anyOf"}}
	}
	var errs []error
	strict(m, "", &errs)
	return errs
}

func strict(m map[string]any, path string, errs *[]error) {
	at := cmp.Or(path, "/")
	add := func(msg string) { *errs = append(*errs, &StrictError{at, msg}) }
	for _, k := range unsupported {
		if _, ok := m[k]; ok {
			add(k + " is not supported for strict schemas")
		}
	}
	if props, ok := m["properties"].(map[string]any); hasType(m, "object") || ok {
		if !ok {
			add("object schema must define properties")
		}
		if ap, ok := m["additionalProperties"].(bool); !ok || ap {
			add("additionalProperties must be false for a strict schema")
		}
		required := stringSet(m["required"])
		for _, name := range sortedKeys(props) {
			if !required[name] {
				add(fmt.Sprintf("required must include declared property %q", name))
			}
		}
	}
	// Then the schemas inside, in the order a reader meets them.
	if props, ok := m["properties"].(map[string]any); ok {
		for _, name := range sortedKeys(props) {
			if sub, ok := props[name].(map[string]any); ok {
				strict(sub, path+"/properties/"+escape(name), errs)
			}
		}
	}
	if sub, ok := m["items"].(map[string]any); ok {
		strict(sub, path+"/items", errs)
	}
	if subs, ok := m["anyOf"].([]any); ok {
		for i, s := range subs {
			if sub, ok := s.(map[string]any); ok {
				strict(sub, path+"/anyOf/"+strconv.Itoa(i), errs)
			}
		}
	}
	for _, table := range []string{"$defs", "definitions"} {
		defs, _ := m[table].(map[string]any)
		for _, name := range sortedKeys(defs) {
			if sub, ok := defs[name].(map[string]any); ok {
				strict(sub, path+"/"+table+"/"+escape(name), errs)
			}
		}
	}
}

// A ValueError is one place where a value does not fit its schema. Path
// points into the value: "/" is the whole of it, "/city" one property,
// "/tags/2" one item of an array.
type ValueError struct {
	Path string
	Msg  string
}

func (e *ValueError) Error() string { return e.Path + ": " + e.Msg }

// Validate says whether value fits schema: nil, or every place where it
// does not, joined (errors.Join, one a line), so that whoever reads it can
// fix them all at once. A schema or a value that is not JSON is an error
// too.
//
// It checks the shape: type, properties, required, additionalProperties,
// items, enum, const, anyOf, oneOf, allOf, and $ref to the schema's own
// $defs or definitions (since lesson 48, anywhere in it). Other keywords (minimum, pattern, format…) it
// skips, as Codex skips the keywords its schema type does not know.
func Validate(schema, value json.RawMessage) error {
	if len(bytes.TrimSpace(schema)) == 0 {
		return nil
	}
	s, err := decode(schema)
	if err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	v, err := decode(value)
	if err != nil {
		return err
	}
	c := checker{root: s}
	c.check(s, v, "")
	return errors.Join(c.errs...)
}

type checker struct {
	root  any
	errs  []error
	depth int // $refs followed, to stop a schema that refers to itself for ever
}

func (c *checker) fail(path, format string, args ...any) {
	c.errs = append(c.errs, &ValueError{cmp.Or(path, "/"), fmt.Sprintf(format, args...)})
}

// check adds to c.errs where v does not fit s; path is v's place.
func (c *checker) check(s, v any, path string) {
	switch s := s.(type) {
	case bool: // true takes anything, false nothing
		if !s {
			c.fail(path, "not allowed here")
		}
		return
	case map[string]any:
		c.object(s, v, path)
	}
}

func (c *checker) object(s map[string]any, v any, path string) {
	if ref, ok := s["$ref"].(string); ok {
		if target, ok := c.resolve(ref); ok && c.depth < 64 {
			c.depth++
			c.check(target, v, path)
			c.depth--
		}
	}
	if types := typeNames(s); len(types) > 0 && !slices.ContainsFunc(types, func(t string) bool { return isType(v, t) }) {
		c.fail(path, "want %s, got %s", strings.Join(types, " or "), typeOf(v))
		return // the rest would only say the same thing again
	}
	if e, ok := s["enum"].([]any); ok && !slices.ContainsFunc(e, func(x any) bool { return equal(x, v) }) {
		c.fail(path, "%s is not one of %s", show(v), showAll(e))
	}
	if x, ok := s["const"]; ok && !equal(x, v) {
		c.fail(path, "want %s, got %s", show(x), show(v))
	}
	if obj, ok := v.(map[string]any); ok {
		props, _ := s["properties"].(map[string]any)
		for _, name := range stringList(s["required"]) {
			if _, ok := obj[name]; !ok {
				c.fail(path, "missing required property %q", name)
			}
		}
		for _, k := range sortedKeys(obj) {
			if sub, ok := props[k]; ok {
				c.check(sub, obj[k], path+"/"+escape(k))
				continue
			}
			switch ap := s["additionalProperties"].(type) {
			case bool:
				if !ap {
					c.fail(path+"/"+escape(k), "unexpected property (the schema has no %q)", k)
				}
			case map[string]any:
				c.check(ap, obj[k], path+"/"+escape(k))
			}
		}
	}
	if arr, ok := v.([]any); ok {
		if items, ok := s["items"]; ok {
			for i, x := range arr {
				c.check(items, x, path+"/"+strconv.Itoa(i))
			}
		}
	}
	if subs, ok := s["allOf"].([]any); ok {
		for _, sub := range subs {
			c.check(sub, v, path)
		}
	}
	if subs, ok := s["anyOf"].([]any); ok && c.matching(subs, v) == 0 {
		c.fail(path, "fits none of anyOf")
	}
	if subs, ok := s["oneOf"].([]any); ok {
		if n := c.matching(subs, v); n != 1 {
			c.fail(path, "fits %d of oneOf, want exactly 1", n)
		}
	}
}

// matching counts the schemas of subs that v fits.
func (c *checker) matching(subs []any, v any) int {
	n := 0
	for _, sub := range subs {
		try := checker{root: c.root, depth: c.depth}
		try.check(sub, v, "")
		if len(try.errs) == 0 {
			n++
		}
	}
	return n
}

// resolve finds a $ref that points inside the schema: "#/$defs/User",
// "#/definitions/User", or since lesson 48 any JSON Pointer from the root,
// percent-encoded or not: "#/$defs/Message/properties/id",
// "#/$defs/Page%20Ref" (schemas from elsewhere have them). Others (a URL,
// another file) are not followed.
func (c *checker) resolve(ref string) (any, bool) {
	tokens, ok := pointer(ref)
	if !ok {
		return nil, false
	}
	v := c.root
	for _, t := range tokens {
		switch x := v.(type) {
		case map[string]any:
			v, ok = x[t]
		case []any:
			i, err := strconv.Atoi(t)
			if ok = err == nil && i >= 0 && i < len(x); ok {
				v = x[i]
			}
		default:
			ok = false
		}
		if !ok {
			return nil, false
		}
	}
	return v, true
}

// decode reads JSON keeping numbers as written, so 3 and 3.5 can be told
// apart for "integer".
func decode(raw json.RawMessage) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("not JSON: %w", err)
	}
	if d.More() {
		return nil, errors.New("not JSON: more than one value")
	}
	return v, nil
}

// typeNames is a schema's "type": one name or a list.
func typeNames(s map[string]any) []string {
	switch t := s["type"].(type) {
	case string:
		return []string{t}
	case []any:
		return stringList(t)
	}
	return nil
}

func hasType(s map[string]any, name string) bool { return slices.Contains(typeNames(s), name) }

func isType(v any, t string) bool {
	switch t {
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		if _, err := n.Int64(); err == nil {
			return true
		}
		f, err := n.Float64() // 3.0 is an integer too
		return err == nil && f == float64(int64(f))
	case "number":
		_, ok := v.(json.Number)
		return ok
	}
	return typeOf(v) == t
}

func typeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

// equal compares two decoded JSON values; numbers by value.
func equal(a, b any) bool {
	an, aok := a.(json.Number)
	bn, bok := b.(json.Number)
	if aok && bok {
		af, _ := an.Float64()
		bf, _ := bn.Float64()
		return af == bf
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

func show(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func showAll(vs []any) string {
	s := make([]string, len(vs))
	for i, v := range vs {
		s[i] = show(v)
	}
	return strings.Join(s, ", ")
}

func stringList(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func stringSet(v any) map[string]bool {
	set := map[string]bool{}
	for _, s := range stringList(v) {
		set[s] = true
	}
	return set
}

// sortedKeys: a decoded object has no order left, and errors should come
// out the same every time.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// escape and unescape a JSON Pointer token (RFC 6901): ~ is ~0, / is ~1.
func escape(s string) string   { return strings.NewReplacer("~", "~0", "/", "~1").Replace(s) }
func unescape(s string) string { return strings.NewReplacer("~1", "/", "~0", "~").Replace(s) }
