// Lesson 48: $ref, and the definitions nothing refers to.

package jsonschema

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// definitionTables are where a schema keeps the schemas $ref points to:
// $defs, and definitions, its older name.
var definitionTables = []string{"$defs", "definitions"}

// eachSchema calls f on every schema directly inside m, at its path, and
// puts back what f returns: the schemas of m's properties, its items, the
// schemas of anyOf, oneOf and allOf, additionalProperties when it is a
// schema and not true or false, and with defs those of m's definition
// tables. An enum's values are data, not schemas, and are not visited:
// {"description": …} in an enum stays. Codex walks a schema the same way
// (for_each_schema_child in tools/src/json_schema/traversal.rs).
func eachSchema(m map[string]any, path string, defs bool, f func(v any, path string) any) {
	if props, ok := m["properties"].(map[string]any); ok {
		for _, name := range sortedKeys(props) {
			props[name] = f(props[name], path+"/properties/"+escape(name))
		}
	}
	if v, ok := m["items"]; ok {
		m["items"] = f(v, path+"/items")
	}
	for _, k := range compositions {
		subs, _ := m[k].([]any)
		for i := range subs {
			subs[i] = f(subs[i], path+"/"+k+"/"+strconv.Itoa(i))
		}
	}
	if v, ok := m["additionalProperties"]; ok {
		if _, isBool := v.(bool); !isBool {
			m["additionalProperties"] = f(v, path+"/additionalProperties")
		}
	}
	if defs {
		for _, table := range definitionTables {
			t, _ := m[table].(map[string]any)
			for _, name := range sortedKeys(t) {
				t[name] = f(t[name], path+"/"+table+"/"+escape(name))
			}
		}
	}
}

// pointer reads a $ref that points inside the schema itself: "#" and a
// JSON Pointer, percent-encoded as a URI fragment may be ("#/$defs/Page%20Ref"
// is the definition "Page Ref"). It returns the pointer's tokens, or false
// for any other $ref (a URL, another file).
func pointer(ref string) ([]string, bool) {
	fragment, ok := strings.CutPrefix(ref, "#")
	if !ok {
		return nil, false
	}
	p, err := url.PathUnescape(fragment)
	if err != nil {
		return nil, false
	}
	if p == "" {
		return nil, true // "#": the root
	}
	rest, ok := strings.CutPrefix(p, "/")
	if !ok {
		return nil, false
	}
	tokens := strings.Split(rest, "/")
	for i, t := range tokens {
		tokens[i] = unescape(t)
	}
	return tokens, true
}

// definition is one schema of a definition table, as a $ref names it.
type definition struct{ table, name string }

// definitionOf is the definition a $ref points into: "#/$defs/User", and
// "#/$defs/User/properties/name" too (the server takes a $ref into a
// definition without strict, and Codex keeps that definition, as here).
func definitionOf(ref string) (definition, bool) {
	tokens, ok := pointer(ref)
	if !ok || len(tokens) < 2 || !slices.Contains(definitionTables, tokens[0]) {
		return definition{}, false
	}
	return definition{tokens[0], tokens[1]}, true
}

// pruneDefinitions drops the definitions of root's tables that nothing
// refers to: no $ref outside the tables, and none in a definition that
// something refers to, however many steps away; a definition that
// refers to itself (a tree of nodes) is kept once something else does.
// It says which it dropped. A $ref to a definition that is not there, or
// to a URL, is left as it is, as Codex leaves it
// (prune_unreachable_definitions in tools/src/json_schema.rs).
func pruneDefinitions(root map[string]any, n *normalizer) {
	var pending []definition
	var outside func(v any, path string) any
	outside = func(v any, path string) any {
		if m, ok := v.(map[string]any); ok {
			if d, ok := refOf(m); ok {
				pending = append(pending, d)
			}
			eachSchema(m, path, false, outside)
		}
		return v
	}
	outside(root, "")
	reachable := map[definition]bool{}
	for len(pending) > 0 {
		d := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reachable[d] {
			continue
		}
		reachable[d] = true
		if t, ok := root[d.table].(map[string]any); ok {
			pending = append(pending, refsIn(t[d.name])...)
		}
	}
	for _, table := range definitionTables {
		t, ok := root[table].(map[string]any)
		if !ok {
			continue
		}
		for _, name := range sortedKeys(t) {
			if !reachable[definition{table, name}] {
				delete(t, name)
				n.note("/"+table+"/"+escape(name), "nothing refers to it: dropped")
			}
		}
		if len(t) == 0 {
			delete(root, table)
		}
	}
}

// refOf is the definition m's $ref points into, if it does.
func refOf(m map[string]any) (definition, bool) {
	ref, ok := m["$ref"].(string)
	if !ok {
		return definition{}, false
	}
	return definitionOf(ref)
}

// refsIn is every definition a $ref anywhere in v points into, enum
// values and all: inside a definition, keeping one too many is cheaper
// than losing one.
func refsIn(v any) []definition {
	var out []definition
	switch v := v.(type) {
	case map[string]any:
		if d, ok := refOf(v); ok {
			out = append(out, d)
		}
		for _, k := range sortedKeys(v) {
			out = append(out, refsIn(v[k])...)
		}
	case []any:
		for _, x := range v {
			out = append(out, refsIn(x)...)
		}
	}
	return out
}
