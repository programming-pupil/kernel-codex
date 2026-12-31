package config

// Lesson 19: the config is checked against what kcodex reads. One list
// says which keys there are: the fields of Values, by their toml tags.
// The keys of [features] are the registry's (package features): a field
// tagged keys:"features". A string field tagged enum:"a,b" takes only
// those values.
//
// A key kcodex does not read is most likely a typo: by default it is let
// through, with a warning that says which layer sets it (Unknown,
// UnknownWarning). With Options.Strict it is an error, that says the file,
// the line and the column. Codex does the same: it warns, and with
// --strict-config it stops (config/src/strict_config.rs).

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/programming-pupil/kernel-codex/features"
)

// valuesType is the type that says which keys there are.
var valuesType = reflect.TypeFor[Values]()

// Unknown is a key kcodex does not read, and a layer that sets it.
type Unknown struct {
	Layer *Layer
	// Path is the key's: KeyPath writes it.
	Path []string
}

// Unknown lists the keys in force that kcodex does not read, each with
// every layer that sets it: the layers lowest first, the keys sorted in
// each. A disabled layer is not in force: its keys are not listed.
func (s *Stack) Unknown() []Unknown {
	return s.unknownOf(valuesType)
}

// unknownOf is Unknown, with typ the type that says which keys there are.
func (s *Stack) unknownOf(typ reflect.Type) []Unknown {
	paths := unknownKeys(s.Effective(), typ, nil)
	var out []Unknown
	for i := range s.Layers {
		l := &s.Layers[i]
		if l.Disabled != "" {
			continue
		}
		for _, p := range paths {
			if _, ok := lookup(l.Values, p); ok {
				out = append(out, Unknown{l, p})
			}
		}
	}
	return out
}

// shownUnknown is how many unknown keys UnknownWarning shows.
const shownUnknown = 3

// UnknownWarning is the warning for the keys of u: how many there are,
// and the first few, with the layer that sets each. "" if u is empty. Its
// words are Codex's (ignored_config_warning).
func UnknownWarning(u []Unknown) string {
	if len(u) == 0 {
		return ""
	}
	setting := "settings"
	if len(u) == 1 {
		setting = "setting"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "kcodex is ignoring %d unrecognized configuration %s. Check for typos or deprecated settings.", len(u), setting)
	for _, k := range u[:min(len(u), shownUnknown)] {
		fmt.Fprintf(&b, "\n  %s: `%s` is ignored.", k.Layer.Name(), KeyPath(k.Path))
	}
	if len(u) > shownUnknown {
		fmt.Fprintf(&b, "\n  ... and %d more ignored settings.", len(u)-shownUnknown)
	}
	return b.String()
}

// unknownKeys lists the keys of t that typ, a struct, has no field for,
// each as a path that starts with path. A table is walked into as far as
// typ says what is in it. A value of the wrong type is not looked into:
// that is for Values to say.
func unknownKeys(t map[string]any, typ reflect.Type, path []string) [][]string {
	var out [][]string
	for _, k := range sortedKeys(t) {
		p := append(path[:len(path):len(path)], k)
		f, ok := fieldOf(typ, k)
		if !ok {
			out = append(out, p)
			continue
		}
		sub, ok := t[k].(map[string]any)
		if !ok {
			continue
		}
		switch ft := f.Type; {
		case f.Tag.Get("keys") == "features":
			for _, name := range sortedKeys(sub) {
				if _, ok := features.All.Lookup(name); !ok {
					out = append(out, append(p[:len(p):len(p)], name))
				}
			}
		case ft.Kind() == reflect.Struct:
			out = append(out, unknownKeys(sub, ft, p)...)
		case ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct:
			// A table that may be left out: a provider's auth (Lesson 27).
			out = append(out, unknownKeys(sub, ft.Elem(), p)...)
		case ft.Kind() == reflect.Map && ft.Elem().Kind() == reflect.Struct:
			// projects."/src/app": any key, then the struct's.
			for _, name := range sortedKeys(sub) {
				if m, ok := sub[name].(map[string]any); ok {
					out = append(out, unknownKeys(m, ft.Elem(), append(p[:len(p):len(p)], name))...)
				}
			}
		}
	}
	return out
}

// fieldOf finds the field of typ whose toml tag is key.
func fieldOf(typ reflect.Type, key string) (reflect.StructField, bool) {
	for i := range typ.NumField() {
		if f := typ.Field(i); tomlName(f) == key {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// tomlName is the key of a field: its toml tag, without the options.
func tomlName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
	return name
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// checkStrict is Options.Strict for one file's values: a key kcodex does
// not read is an error, that says where in the file it is: the first such
// key in the file, the one the user comes to first. b is the file's TOML.
func checkStrict(file string, b []byte, v map[string]any) error {
	var first []string
	var row, col int
	for _, p := range unknownKeys(v, valuesType, nil) {
		r, c := locate(b, p)
		if first == nil || r < row || r == row && c < col {
			first, row, col = p, r, c
		}
	}
	if first == nil {
		return nil
	}
	return fmt.Errorf("%s:%d:%d: unknown configuration field `%s`", file, row, col, KeyPath(first))
}

// checkStrictFlags is Options.Strict for the command line.
func checkStrictFlags(l Layer) error {
	if paths := unknownKeys(l.Values, valuesType, nil); len(paths) > 0 {
		return fmt.Errorf("unknown configuration field `%s` in -c", KeyPath(paths[0]))
	}
	return nil
}

// locate finds where path is first written in the TOML b: the line and
// the column of the key that names it, its last part, in a [table]
// header, a dotted key, an inline table. 1, 1 if it finds none (Codex
// says 1:1 too).
func locate(b []byte, path []string) (row, col int) {
	var p unstable.Parser
	p.Reset(b)
	var table []string
	for p.NextExpression() {
		e := p.Expression()
		var key *unstable.Node
		switch e.Kind {
		case unstable.Table, unstable.ArrayTable:
			parts := keyParts(e.Key())
			table = names(parts)
			key = matchKey(parts, nil, path)
		case unstable.KeyValue:
			key = findIn(e, table, path)
		}
		if key != nil {
			pos := p.Shape(key.Raw).Start
			return pos.Line, pos.Column
		}
	}
	return 1, 1
}

// findIn finds path in kv, a key = value in the table prefix: in its key,
// or in its value if that is an inline table.
func findIn(kv *unstable.Node, prefix, path []string) *unstable.Node {
	parts := keyParts(kv.Key())
	if key := matchKey(parts, prefix, path); key != nil {
		return key
	}
	full := append(prefix[:len(prefix):len(prefix)], names(parts)...)
	if v := kv.Value(); v.Kind == unstable.InlineTable && isPrefix(full, path) {
		for it := v.Children(); it.Next(); {
			if n := it.Node(); n.Kind == unstable.KeyValue {
				if key := findIn(n, full, path); key != nil {
					return key
				}
			}
		}
	}
	return nil
}

// matchKey says which part of a key names path, the key's parts coming
// after prefix: nil if the key does not name path.
func matchKey(parts []*unstable.Node, prefix, path []string) *unstable.Node {
	i := len(path) - 1 - len(prefix) // the part that would name path
	if i < 0 || i >= len(parts) || !isPrefix(prefix, path) {
		return nil
	}
	if !slices.Equal(names(parts[:i+1]), path[len(prefix):]) {
		return nil
	}
	return parts[i]
}

func isPrefix(prefix, path []string) bool {
	return len(prefix) <= len(path) && slices.Equal(prefix, path[:len(prefix)])
}

func keyParts(it unstable.Iterator) []*unstable.Node {
	var out []*unstable.Node
	for it.Next() {
		out = append(out, it.Node())
	}
	return out
}

func names(parts []*unstable.Node) []string {
	out := make([]string, len(parts))
	for i, n := range parts {
		out[i] = string(bytes.Clone(n.Data))
	}
	return out
}

// checkEnums checks the strings of v tagged enum: each must be one of the
// values the tag lists, or "", not set. In a table of strings tagged enum,
// each entry must be one of them (Lesson 53), and so in a list (Lesson 108). path is v's key; the error
// says the key, its value and the layer that set it.
func (s *Stack) checkEnums(v reflect.Value, path []string) error {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			p := append(path[:len(path):len(path)], tomlName(f))
			if enum := f.Tag.Get("enum"); enum != "" {
				allowed := strings.Split(enum, ",")
				switch is := v.Field(i).Interface().(type) {
				case map[string]string:
					for _, k := range sortedKeys(is) {
						if !slices.Contains(allowed, is[k]) {
							return s.notOneOf(append(p[:len(p):len(p)], k), is[k], allowed)
						}
					}
				case []string:
					for _, val := range is {
						if !slices.Contains(allowed, val) {
							return s.notOneOf(p, val, allowed)
						}
					}
				default:
					if val := v.Field(i).String(); val != "" && !slices.Contains(allowed, val) {
						return s.notOneOf(p, val, allowed)
					}
				}
				continue
			}
			if err := s.checkEnums(v.Field(i), p); err != nil {
				return err
			}
		}
	case reflect.Map:
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, k := range keys {
			if err := s.checkEnums(v.MapIndex(k), append(path[:len(path):len(path)], k.String())); err != nil {
				return err
			}
		}
	}
	return nil
}

// notOneOf is the error for val, at path, which is not one of allowed.
func (s *Stack) notOneOf(path []string, val string, allowed []string) error {
	key := KeyPath(path)
	return fmt.Errorf("config: %s = %s%s: want %s", key, Format(val), s.from(key), oneOf(allowed))
}

// oneOf writes the values allowed: "a" or "b"; "a", "b" or "c".
func oneOf(allowed []string) string {
	q := make([]string, len(allowed))
	for i, a := range allowed {
		q[i] = Format(a)
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " or " + q[len(q)-1]
}
