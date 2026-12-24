package codemode

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Type is a JSON schema as a TypeScript type, on one line:
//
//	{"type":"object","properties":{"id":{"type":"integer"}}}   { id?: number }
//
// It is how a script is told what a tool gives it: the model has read far
// more TypeScript than JSON schemas, and the type is a quarter as long.
// What it has no word for is unknown: a $ref, an allOf, a schema that is
// true. A property's description goes after it, in a comment.
func Type(schema json.RawMessage) string {
	var s struct {
		Type        any                        `json:"type"`
		Const       json.RawMessage            `json:"const"`
		Enum        []json.RawMessage          `json:"enum"`
		AnyOf       []json.RawMessage          `json:"anyOf"`
		OneOf       []json.RawMessage          `json:"oneOf"`
		Items       json.RawMessage            `json:"items"`
		Properties  map[string]json.RawMessage `json:"properties"`
		Required    []string                   `json:"required"`
		Additional  json.RawMessage            `json:"additionalProperties"`
		Description string                     `json:"description"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return "unknown"
	}
	switch {
	case s.Const != nil:
		return string(s.Const)
	case s.Enum != nil:
		return union(s.Enum, func(v json.RawMessage) string { return string(v) })
	case s.AnyOf != nil:
		return union(s.AnyOf, Type)
	case s.OneOf != nil:
		return union(s.OneOf, Type)
	}
	if several, ok := s.Type.([]any); ok { // ["string", "null"]
		return union(several, func(t any) string {
			one := map[string]json.RawMessage{}
			_ = json.Unmarshal(schema, &one)
			one["type"], _ = json.Marshal(t)
			b, _ := json.Marshal(one)
			return Type(b)
		})
	}
	switch s.Type {
	case "string", "boolean", "null":
		return s.Type.(string)
	case "integer", "number":
		return "number"
	case "array":
		item := Type(s.Items)
		if strings.Contains(item, " | ") {
			item = "(" + item + ")"
		}
		return item + "[]"
	case "object":
		if len(s.Properties) == 0 {
			value := "unknown"
			if len(s.Additional) > 0 && s.Additional[0] == '{' {
				value = Type(s.Additional)
			}
			return "Record<string, " + value + ">"
		}
		var fields []string
		for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
			var p struct{ Description string }
			_ = json.Unmarshal(s.Properties[name], &p)
			field := key(name)
			if !slices.Contains(s.Required, name) {
				field += "?"
			}
			field += ": " + Type(s.Properties[name])
			if p.Description != "" {
				field += " /* " + strings.ReplaceAll(strings.Join(strings.Fields(p.Description), " "), "*/", "* /") + " */"
			}
			fields = append(fields, field)
		}
		return "{ " + strings.Join(fields, "; ") + " }"
	}
	return "unknown"
}

// union is the types of vs, each once, and unknown alone if one is.
func union[T any](vs []T, f func(T) string) string {
	var ts []string
	for _, v := range vs {
		t := f(v)
		if t == "unknown" {
			return t
		}
		if !slices.Contains(ts, t) {
			ts = append(ts, t)
		}
	}
	return strings.Join(ts, " | ")
}

// key is name as a property is written: in quotes if it must be.
func key(name string) string {
	if identifier(name) == name {
		return name
	}
	b, _ := json.Marshal(name)
	return string(b)
}

// identifier is name with _ for each character that a name in JavaScript
// cannot have there: get-order is get_order, else tools.get-order would be
// a subtraction. Codex: normalize_code_mode_identifier.
func identifier(name string) string {
	var b strings.Builder
	for i, c := range name {
		switch {
		case c == '_' || c == '$' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z', '0' <= c && c <= '9' && i > 0:
			b.WriteRune(c)
		case '0' <= c && c <= '9':
			b.WriteString("_" + string(c))
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Names are the names of tools as a script has them, one for each of
// qualified, "get-order", "shop.get_order": get_order and
// shop__get_order. Two that come out the same are told apart by a number.
// (Codex keeps the first, and leaves the other out.)
func Names(qualified []string) []string {
	taken := map[string]bool{}
	names := make([]string, len(qualified))
	for i, q := range qualified {
		name := identifier(strings.ReplaceAll(q, ".", "__"))
		for n, first := 2, name; taken[name]; n++ {
			name = fmt.Sprintf("%s_%d", first, n)
		}
		taken[name], names[i] = true, name
	}
	return names
}
