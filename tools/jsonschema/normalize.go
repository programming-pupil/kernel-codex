// Lesson 48: schemas someone else wrote.
//
// The tools so far had schemas written here, to the rules of lesson 47. A
// tool from somewhere else (a library user's, later a host program's or an
// MCP server's) comes with a schema written to nobody's rules: no type,
// true for a schema, const, keywords for people (title, examples), and
// definitions nothing uses. The server takes most of it without strict
// (lesson 48 sent a few such schemas: all came back 200), but every
// request carries all of it, and the code here that reads a schema (the
// argument check, the size count, compaction) would have to know every
// way of writing one. So a schema from outside is first made into one way
// of writing it (Normalize), then cut down when it is too big (Compact).

package jsonschema

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// A Change is one thing Normalize or Compact did to a schema. Path points
// into the schema as it came (a JSON Pointer, "/" the root).
type Change struct {
	Path string
	What string
}

func (c Change) String() string { return c.Path + ": " + c.What }

// keywords are the ones a normalized schema keeps, in the order it writes
// them: the fields of Codex's JsonSchema (tools/src/json_schema/types.rs),
// in its order, but its encrypted marker, which is Codex's own (Lesson
// 130), not a schema's. Codex reads a schema into that struct, so what is
// not a field is gone; writing the same keys in the same order makes the
// same bytes, and so the same size against a budget (Compact).
var keywords = []string{
	"$ref", "type", "description", "enum", "items", "minItems", "properties",
	"required", "additionalProperties", "anyOf", "oneOf", "allOf", "$defs", "definitions",
}

// types are the names "type" may have.
var types = []string{"string", "number", "boolean", "integer", "object", "array", "null"}

// compositions are the keywords that combine schemas.
var compositions = []string{"anyOf", "oneOf", "allOf"}

// Normalize makes a schema someone else wrote into the subset of JSON
// Schema kcodex sends and reads, and says what it changed. The rules are
// Codex's (sanitize_json_schema in tools/src/json_schema.rs):
//
//   - a schema with no type gets one, guessed from its keywords:
//     properties, required or additionalProperties make it an object, items
//     an array, format a string, minimum and the like a number; one with
//     $ref, anyOf, oneOf or allOf is left without;
//   - const becomes an enum of one value;
//   - an object gets "properties": {} if it has none, an array "items";
//   - a schema with nothing to go on becomes {}, which takes anything;
//   - keywords outside the subset (title, format, pattern, examples…)
//     are dropped, and so are values of the wrong kind (a description
//     that is not a string);
//   - definitions nothing refers to are dropped: they cost tokens every
//     request and tell the model nothing (pruneDefinitions);
//   - the root is an object: its properties, missing or null, become {}
//     (Codex does that for MCP tools, parse_mcp_tool), and a root that can
//     only be null is refused, as Codex refuses it.
//
// Three of Codex's rules make a schema turn away values its writer plainly
// let through, and kcodex checks a call's arguments against the schema
// before the tool runs (Lesson 47): it would turn away arguments the tool
// takes. So where those three would take less, Normalize takes more:
//
//   - true or false as a schema becomes {}; Codex writes {"type":"string"},
//     though its comment calls that "accept-all";
//   - an array without items gets "items": {}; Codex's gets strings;
//   - an enum of values that are not all strings gets no type; Codex
//     guesses "string" for any enum, and then not one of [1, 2, 3] fits.
//
// A type guessed from keywords narrows a schema too, read to the letter:
// {"minimum": 1} takes "abc", {"type": "number", "minimum": 1} does not.
// But it narrows it to what its writer meant, and stays, as in Codex.
//
// What comes back is compact JSON, its keys in the order of keywords,
// properties and definitions sorted by name, as Codex writes them.
func Normalize(schema json.RawMessage) (json.RawMessage, []Change, error) {
	root, err := decode(schema)
	if err != nil {
		return nil, nil, err
	}
	m, ok := root.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("the schema of a tool's arguments must be an object, not %s", typeOf(root))
	}
	var n normalizer
	if p, ok := m["properties"]; !ok || p == nil {
		m["properties"] = map[string]any{}
		n.note("", "no properties at the root: {}")
	}
	out := n.schema(m, "").(map[string]any)
	if t := typeNames(out); len(t) == 1 && t[0] == "null" {
		return nil, n.changes, fmt.Errorf("the schema of a tool's arguments must not be just null")
	}
	pruneDefinitions(out, &n)
	return encode(out), n.changes, nil
}

type normalizer struct{ changes []Change }

func (n *normalizer) note(path, format string, args ...any) {
	n.changes = append(n.changes, Change{cmp.Or(path, "/"), fmt.Sprintf(format, args...)})
}

// schema returns v, a value where a schema goes, normalized; path is its
// place. The schemas inside are done first, then the schema itself.
func (n *normalizer) schema(v any, path string) any {
	m, ok := v.(map[string]any)
	if !ok {
		if b, ok := v.(bool); ok {
			n.note(path, "%v as a schema: {}", b)
		} else {
			n.note(path, "%s where a schema goes: {}", typeOf(v))
		}
		return map[string]any{}
	}
	if len(m) == 0 {
		return m // {} takes anything already
	}
	out := map[string]any{}
	var dropped []string
	for _, k := range sortedKeys(m) {
		v, at := m[k], path+"/"+escape(k)
		switch k {
		case "properties", "$defs", "definitions":
			table, ok := v.(map[string]any)
			if !ok {
				n.note(at, "%s, not an object: dropped", typeOf(v))
				continue
			}
			done := make(map[string]any, len(table))
			for _, name := range sortedKeys(table) {
				done[name] = n.schema(table[name], at+"/"+escape(name))
			}
			out[k] = done
		case "items":
			out[k] = n.schema(v, at)
		case "additionalProperties":
			if b, ok := v.(bool); ok {
				out[k] = b
			} else {
				out[k] = n.schema(v, at)
			}
		case "anyOf", "oneOf", "allOf":
			subs, ok := v.([]any)
			if !ok {
				n.note(at, "%s, not a list: dropped", typeOf(v))
				continue
			}
			done := make([]any, len(subs))
			for i, sub := range subs {
				done[i] = n.schema(sub, fmt.Sprintf("%s/%d", at, i))
			}
			out[k] = done
		case "const":
			out["enum"] = []any{v}
			n.note(at, "const: enum of one value")
		case "enum":
			if l, ok := v.([]any); ok {
				out[k] = l
			} else {
				n.note(at, "%s, not a list: dropped", typeOf(v))
			}
		case "required":
			l, ok := v.([]any)
			if !ok {
				n.note(at, "%s, not a list: dropped", typeOf(v))
				continue
			}
			names := stringList(l)
			if len(names) < len(l) {
				n.note(at, "names that are not strings: dropped")
			}
			out[k] = anyList(names)
		case "$ref", "description":
			if s, ok := v.(string); ok {
				out[k] = s
			} else {
				n.note(at, "%s, not a string: dropped", typeOf(v))
			}
		case "minItems":
			if x, ok := v.(json.Number); ok && isCount(x) {
				out[k] = x
			} else {
				n.note(at, "%s, not a count: dropped", show(v))
			}
		case "type":
			// below, once the keywords it is guessed from are known
		default:
			dropped = append(dropped, k)
		}
	}
	if len(dropped) > 0 {
		n.note(path, "dropped %s", strings.Join(dropped, ", "))
	}

	names := n.typeNames(m, path)
	if len(names) == 0 {
		if _, ok := out["$ref"]; ok || hasAny(out, compositions...) {
			return out
		}
		guess, why := guessType(m, out)
		if guess == "" {
			if why != "" {
				n.note(path, "%s", why)
				return out
			}
			n.note(path, "nothing to go on: {}")
			return map[string]any{}
		}
		names = []string{guess}
		n.note(path, "no type: %s, %s", guess, why)
	}
	if len(names) == 1 {
		out["type"] = names[0]
	} else {
		out["type"] = anyList(names)
	}
	if _, ok := out["properties"]; slices.Contains(names, "object") && !ok {
		out["properties"] = map[string]any{}
		n.note(path, "an object without properties: {}")
	}
	if _, ok := out["items"]; slices.Contains(names, "array") && !ok {
		out["items"] = map[string]any{}
		n.note(path, "an array without items: {}")
	}
	return out
}

// typeNames is m's type, the names that are types; the others it notes.
func (n *normalizer) typeNames(m map[string]any, path string) []string {
	t, ok := m["type"]
	if !ok {
		return nil
	}
	var given []string
	switch t := t.(type) {
	case string:
		given = []string{t}
	case []any:
		given = stringList(t)
	}
	var names, unknown []string
	for _, name := range given {
		if slices.Contains(types, name) {
			names = append(names, name)
		} else {
			unknown = append(unknown, fmt.Sprintf("%q", name))
		}
	}
	if len(given) == 0 || len(unknown) > 0 {
		n.note(path+"/type", "not a type: %s", cmp.Or(strings.Join(unknown, ", "), show(t)))
	}
	return names
}

// guessType guesses the type of a schema that gives none, from m, the
// schema as it came, and out, what is kept of it; why says from what. A
// guess of "" with a why is a schema best left without a type.
func guessType(m, out map[string]any) (guess, why string) {
	switch {
	case hasAny(m, "properties", "required", "additionalProperties"):
		return "object", "it has properties, required or additionalProperties"
	case hasAny(m, "items", "prefixItems"):
		return "array", "it has items"
	case hasAny(out, "enum"):
		l, _ := out["enum"].([]any)
		if len(l) > 0 && !slices.ContainsFunc(l, func(v any) bool { _, ok := v.(string); return !ok }) {
			return "string", "its enum is strings"
		}
		return "", "an enum not all strings: no type"
	case hasAny(m, "format"):
		return "string", "it has format"
	case hasAny(m, "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"):
		return "number", "it has minimum, maximum or multipleOf"
	}
	return "", ""
}

func hasAny(m map[string]any, keys ...string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { _, ok := m[k]; return ok })
}

func anyList(names []string) []any {
	l := make([]any, len(names))
	for i, s := range names {
		l[i] = s
	}
	return l
}

// isCount says whether x is a whole number, 0 or more.
func isCount(x json.Number) bool {
	i, err := x.Int64()
	return err == nil && i >= 0
}

// Size is how many bytes a normalized schema takes, written as Normalize
// writes it: compact UTF-8 JSON. Compact counts with it.
func Size(schema json.RawMessage) int {
	v, err := decode(schema)
	if err != nil {
		return len(schema)
	}
	return len(encode(v))
}

// encode writes a normalized schema: compact, the keys of a schema in the
// order of keywords, the schemas of a table sorted by name. Values that
// are not schemas (an enum's) are written by encoding/json, which sorts an
// object's keys; neither escapes <, > or &, as Codex's serde_json does not.
func encode(v any) json.RawMessage {
	var b bytes.Buffer
	writeSchema(&b, v)
	return b.Bytes()
}

func writeSchema(b *bytes.Buffer, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		writeValue(b, v)
		return
	}
	b.WriteByte('{')
	first := true
	for _, k := range keywords {
		v, ok := m[k]
		if !ok {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		writeValue(b, k)
		b.WriteByte(':')
		switch k {
		case "items", "additionalProperties":
			writeSchema(b, v)
		case "properties", "$defs", "definitions":
			table, _ := v.(map[string]any)
			b.WriteByte('{')
			for i, name := range sortedKeys(table) {
				if i > 0 {
					b.WriteByte(',')
				}
				writeValue(b, name)
				b.WriteByte(':')
				writeSchema(b, table[name])
			}
			b.WriteByte('}')
		case "anyOf", "oneOf", "allOf":
			subs, _ := v.([]any)
			b.WriteByte('[')
			for i, sub := range subs {
				if i > 0 {
					b.WriteByte(',')
				}
				writeSchema(b, sub)
			}
			b.WriteByte(']')
		default:
			writeValue(b, v)
		}
	}
	b.WriteByte('}')
}

func writeValue(b *bytes.Buffer, v any) {
	e := json.NewEncoder(b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v) // decoded JSON always encodes
	b.Truncate(b.Len() - 1)
}
