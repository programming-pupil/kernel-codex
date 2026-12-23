// Lesson 48: a schema too big to send with every request.

package jsonschema

import (
	"cmp"
	"encoding/json"
	"fmt"
)

// DefaultBudget is how many bytes a schema from elsewhere may take, as
// Normalize writes it, before Compact cuts it down: Codex's
// DEFAULT_COMPACT_TOOL_SCHEMA_BYTES (tools/src/json_schema/compaction.rs).
// Codex lets an MCP server's config set its own (tool_input_schema_max_bytes).
const DefaultBudget = 5000

// deepest is how deep a schema with schemas inside may be before the
// third pass makes it {}: the root is 0, its properties 1. Codex's
// MAX_COMPACT_TOOL_SCHEMA_DEPTH.
const deepest = 3

// A Pass is one step Compact took: its name, the size before and after,
// and what it took out.
type Pass struct {
	Name          string
	Before, After int
	Changes       []Change
}

// passes are Compact's steps, the least lost first, in Codex's order
// (LARGE_SCHEMA_COMPACTION_PASSES): the model loses the words before the
// shapes, the shapes far down before those near the top, and the choices
// last.
var passes = []struct {
	name string
	run  func(v any, path string, changes *[]Change) any
}{
	{"descriptions", stripDescriptions},
	{"definitions", dropDefinitions},
	{"deep schemas", func(v any, path string, changes *[]Change) any { return collapseDeep(v, path, 0, changes) }},
	{"anyOf, oneOf, allOf", pruneCompositions},
}

// Compact cuts a normalized schema down to budget bytes, as Size counts
// them, a pass at a time, while it is still bigger:
//
//  1. every description goes, the root's, the properties', the
//     definitions'; a property called "description" stays;
//  2. the definitions go, and every $ref to one becomes {};
//  3. a schema 3 levels down, or deeper, that has schemas inside becomes {};
//  4. a schema with anyOf, oneOf or allOf becomes {}.
//
// Each pass loses more than the one before, and a pass only runs when the
// ones before it were not enough. The argument names at the top stay, so
// the model still sees what it may pass. The schema may still be over
// budget after the last pass (a thousand properties): it goes as it is,
// as Codex sends it; cutting the JSON short would send something that is
// not a schema. It says what each pass took out.
//
// It is Codex's compact_large_tool_schema, pass for pass.
func Compact(schema json.RawMessage, budget int) (json.RawMessage, []Pass, error) {
	v, err := decode(schema)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, nil, fmt.Errorf("a schema must be an object, not %s", typeOf(v))
	}
	var done []Pass
	for _, p := range passes {
		before := len(encode(v))
		if before <= budget {
			break
		}
		var changes []Change
		v = p.run(v, "", &changes)
		done = append(done, Pass{p.name, before, len(encode(v)), changes})
	}
	return encode(v), done, nil
}

func change(changes *[]Change, path, what string) {
	*changes = append(*changes, Change{cmp.Or(path, "/"), what})
}

// stripDescriptions is pass 1. It goes into the definitions too.
func stripDescriptions(v any, path string, changes *[]Change) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if _, ok := m["description"]; ok {
		delete(m, "description")
		change(changes, path+"/description", "dropped")
	}
	eachSchema(m, path, true, func(v any, path string) any { return stripDescriptions(v, path, changes) })
	return m
}

// dropDefinitions is pass 2. The $refs become {} before the tables go,
// so that nothing is left pointing at a definition that is not there.
func dropDefinitions(v any, path string, changes *[]Change) any {
	v = refsToEmpty(v, path, changes)
	if m, ok := v.(map[string]any); ok {
		for _, table := range definitionTables {
			t, ok := m[table].(map[string]any)
			if !ok {
				continue
			}
			for _, name := range sortedKeys(t) {
				change(changes, path+"/"+table+"/"+escape(name), "dropped")
			}
			delete(m, table)
		}
	}
	return v
}

func refsToEmpty(v any, path string, changes *[]Change) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if d, ok := refOf(m); ok {
		change(changes, path, "$ref to "+d.name+": {}")
		return map[string]any{}
	}
	eachSchema(m, path, false, func(v any, path string) any { return refsToEmpty(v, path, changes) })
	return m
}

// collapseDeep is pass 3; depth is v's.
func collapseDeep(v any, path string, depth int, changes *[]Change) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if depth >= deepest && hasSchemasInside(m) {
		change(changes, path, fmt.Sprintf("%d levels down: {}", depth))
		return map[string]any{}
	}
	eachSchema(m, path, false, func(v any, path string) any { return collapseDeep(v, path, depth+1, changes) })
	return m
}

// hasSchemasInside says whether m is more than one value: it has
// properties, items, anyOf, oneOf, allOf, additionalProperties or a $ref.
// Codex's is_complex_schema_object.
func hasSchemasInside(m map[string]any) bool {
	return hasAny(m, "properties", "items", "anyOf", "oneOf", "allOf", "additionalProperties", "$ref")
}

// pruneCompositions is pass 4.
func pruneCompositions(v any, path string, changes *[]Change) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if hasAny(m, compositions...) {
		change(changes, path, "anyOf, oneOf or allOf: {}")
		return map[string]any{}
	}
	eachSchema(m, path, false, func(v any, path string) any { return pruneCompositions(v, path, changes) })
	return m
}
