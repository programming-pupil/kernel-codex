package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/programming-pupil/kernel-codex/features"
)

// Lesson 19: config.schema.json, next to this file, says the same as
// Values, for an editor: the keys there are, their types, the values an
// enum key takes, the features with what each does. An editor that reads
// TOML with a JSON Schema (Taplo, and the editors that use it) completes
// keys and underlines the ones that are not, as the user types: a first
// line `#:schema <its address>` in config.toml says where the schema is.
// Schema makes it from Values, as Codex makes its own from its types
// (core/config.schema.json, with schemars); a test checks that the file
// is what Schema makes, so the two cannot drift apart.

// SchemaFile is the schema's file, in this package's folder.
const SchemaFile = "config.schema.json"

// Schema is the JSON Schema of a config file, made from Values: written
// out as the file is, its keys sorted, two spaces to a level.
func Schema() ([]byte, error) {
	s := schemaOf(valuesType, "")
	s["$schema"] = "http://json-schema.org/draft-07/schema#"
	s["title"] = "kcodex config.toml"
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// schemaOf is the schema of a value of typ; keys is its field's keys tag.
func schemaOf(typ reflect.Type, keys string) map[string]any {
	switch {
	case keys == "features":
		props := map[string]any{}
		for _, f := range features.All {
			def := "off"
			if f.Default {
				def = "on"
			}
			props[f.Key] = map[string]any{
				"type":        "boolean",
				"description": fmt.Sprintf("%s. %s; %s by default.", capitalize(f.Doc), capitalize(f.Stage.String()), def),
			}
		}
		return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	case keys == "filesystem": // Lesson 119: a path, and what may be done; or a table of paths below it
		mode := map[string]any{"type": "string", "enum": []string{"deny", "read", "write"}}
		return map[string]any{"type": "object", "additionalProperties": map[string]any{
			"anyOf": []any{mode, map[string]any{"type": "object", "additionalProperties": mode}, map[string]any{"type": "integer"}},
		}}
	case typ.Kind() == reflect.Struct:
		props := map[string]any{}
		for i := range typ.NumField() {
			f := typ.Field(i)
			p := schemaOf(f.Type, f.Tag.Get("keys"))
			if enum := f.Tag.Get("enum"); enum != "" {
				of := p
				switch f.Type.Kind() { // of each entry
				case reflect.Map: // Lesson 53
					of = p["additionalProperties"].(map[string]any)
				case reflect.Slice: // Lesson 108
					of = p["items"].(map[string]any)
				}
				of["enum"] = strings.Split(enum, ",")
			}
			props[tomlName(f)] = p
		}
		return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	case typ.Kind() == reflect.Pointer: // not set is the default (Lesson 26)
		return schemaOf(typ.Elem(), keys)
	case typ.Kind() == reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaOf(typ.Elem(), "")}
	case typ.Kind() == reflect.Slice:
		return map[string]any{"type": "array", "items": schemaOf(typ.Elem(), "")}
	case typ.Kind() == reflect.String:
		return map[string]any{"type": "string"}
	case typ.Kind() == reflect.Bool:
		return map[string]any{"type": "boolean"}
	case typ.Kind() == reflect.Int64, typ.Kind() == reflect.Int:
		return map[string]any{"type": "integer"}
	case typ.Kind() == reflect.Float64: // a price (Lesson 89)
		return map[string]any{"type": "number"}
	}
	panic("config: no schema for " + typ.String()) // a field of a new kind: add it here
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
