// Package config reads kcodex's configuration: layers of TOML, from the
// defaults built into kcodex up to the command line, merged into one.
// Lesson 18 adds it.
//
// A layer is one source: the built-in defaults, the machine's system
// file, an admin's config server, the user's file, a profile's file, a
// project's file, the command line, an admin's managed file. Each holds
// only the keys it sets. A higher layer wins key by key: tables merge,
// any other value, an array too, replaces the one below it. Which layer
// set each key is kept, for whoever needs to know why a value is what it
// is (kcodex debug config).
//
// Codex does the same in its codex-config crate: a ConfigLayerStack, its
// effective_config and its origins (config/src/state.rs).
package config

import (
	_ "embed"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Kind is where a layer comes from. Kinds are in order of precedence: a
// layer of a later kind wins over one of an earlier kind.
type Kind int

const (
	// Defaults are built into kcodex (defaults.toml, next to this file).
	Defaults Kind = iota
	// System is the machine's file, for every user on it.
	System
	// Cloud is a config fragment a config server sent: an admin's
	// defaults, below the user's own. Codex's EnterpriseManaged layers.
	// Lesson 20.
	Cloud
	// User is the file in the kcodex home.
	User
	// Profile is the file of a profile picked on the command line (-p
	// work): work.config.toml in the kcodex home, on top of the user's
	// config.toml. Lesson 19.
	Profile
	// Project is a .kcodex/config.toml in a project: one layer for each
	// folder from the project root down to the working directory.
	Project
	// Flags are what the command line sets: -c key=value, and the flags
	// that stand for a key (-m, -e).
	Flags
	// Managed is the admin's managed_config.toml, next to the system file:
	// on top of everything, the command line too. Codex still reads its
	// own, /etc/codex/managed_config.toml, as the layer above all, while
	// it is phased out for requirements.toml. Lesson 20.
	Managed
)

func (k Kind) String() string {
	switch k {
	case Defaults:
		return "defaults"
	case System:
		return "system"
	case Cloud:
		return "cloud"
	case User:
		return "user"
	case Profile:
		return "profile"
	case Project:
		return "project"
	case Flags:
		return "flags"
	case Managed:
		return "managed"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Layer is one source of configuration.
type Layer struct {
	Kind Kind
	// Path is the file the layer was read from, or for a project layer
	// its .kcodex folder, or for a Cloud layer its fragment's name and
	// id. "" for Defaults and Flags.
	Path string
	// Values is the layer's TOML, as a table: a value is a string, an
	// int64, a float64, a bool, a []any, a map[string]any or one of
	// TOML's dates and times.
	Values map[string]any
	// Missing reports that there was no file: the layer is empty.
	Missing bool
	// Disabled, if not "", says why the layer is left out of the merge.
	// The layer is kept all the same, so that one can see it was there.
	Disabled string
	// raw is the text Values were read from: where a line stands in it is what a person who wants it changed asks
	// first (Lesson 119). nil: there was none.
	raw []byte
	// permissions are what a project says of them, default_permissions and [permissions]: not in Values, for
	// it does not come on top of what the user says. Lesson 119.
	permissions map[string]any
}

// Permissions says whether l is a project's, and says what may be read and written there. It may take something
// away from what the user says, and give nothing: Stack.Profiles. Lesson 119.
func (l *Layer) Permissions() bool { return len(l.permissions) > 0 && l.Disabled == "" }

// Stack is the layers, lowest precedence first, disabled ones included.
type Stack struct {
	Layers []Layer
	// Project is what Load found out about the project, if it was given
	// a working directory.
	Project ProjectInfo
	// Warnings are what Load let pass, but the user should know.
	Warnings []string
	// Requirements are what the admin enforces, on top of the layers:
	// Enforce applies them. Lesson 20.
	Requirements Requirements
	// flagsDir is the folder a path the command line sets is relative to:
	// the working directory, or the kcodex home without one. Lesson 22.
	flagsDir string
}

// Effective is the configuration in force: the enabled layers merged,
// lowest first. It is a new table; changing it changes no layer.
func (s *Stack) Effective() map[string]any {
	out := map[string]any{}
	for _, l := range s.Layers {
		if l.Disabled == "" {
			Merge(out, l.Values)
		}
	}
	return out
}

// Origins says, for each value in force, which layer set it: the key is
// its path, as KeyPath writes it. An array is one value: it has one origin.
func (s *Stack) Origins() map[string]*Layer {
	out := map[string]*Layer{}
	walk(s.Effective(), nil, func(path []string, _ any) {
		// The value in force at a path is the one of the highest layer
		// that has that path: a layer above it would have replaced it.
		for i := len(s.Layers) - 1; i >= 0; i-- {
			l := &s.Layers[i]
			if l.Disabled != "" {
				continue
			}
			if _, ok := lookup(l.Values, path); ok {
				out[KeyPath(path)] = l
				return
			}
		}
	})
	return out
}

// walk calls f for each value of t that is not a table, with its path, in
// no particular order.
func walk(t map[string]any, path []string, f func([]string, any)) {
	for k, v := range t {
		p := append(path[:len(path):len(path)], k)
		if sub, ok := v.(map[string]any); ok {
			walk(sub, p, f)
			continue
		}
		f(p, v)
	}
}

// lookup finds the value at path in t.
func lookup(t map[string]any, path []string) (any, bool) {
	var v any = t
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// KeyPath writes a path the way TOML writes a dotted key: a part that is
// not a bare key is quoted, as in projects."/src/app".trust_level.
func KeyPath(path []string) string {
	parts := make([]string, len(path))
	for i, k := range path {
		if bareKey.MatchString(k) {
			parts[i] = k
		} else {
			parts[i] = quote(k)
		}
	}
	return strings.Join(parts, ".")
}

// quote writes s as a TOML basic string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Format writes a value the way TOML writes it: strings in double quotes,
// arrays in brackets, tables inline with their keys sorted.
func Format(v any) string {
	switch v := v.(type) {
	case string:
		return quote(v)
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = Format(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = KeyPath([]string{k}) + " = " + Format(v[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

//go:embed defaults.toml
var defaultsTOML []byte

// DefaultsLayer is the layer built into kcodex: the values that hold when
// no file and no flag sets them. Codex packs one too (config/defaults.toml,
// the PackagedDefaults layer, below all the others).
func DefaultsLayer() Layer {
	var v map[string]any
	if err := toml.Unmarshal(defaultsTOML, &v); err != nil {
		panic("config: defaults.toml: " + err.Error()) // a build error
	}
	return Layer{Kind: Defaults, Values: v}
}
