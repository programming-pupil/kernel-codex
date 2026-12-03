package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Override is one key set on the command line: -c key=value.
type Override struct {
	// Path is the key, cut at the dots: model_reasoning_effort, or
	// tui, notifications, sound.
	Path []string
	// Value is the value, as TOML reads it.
	Value any
}

// ParseOverride reads "key=value". The key is a dotted path; the value is
// TOML: -c 'project_root_markers=[".git", ".hg"]', -c tui.sound=false.
// A value that is not TOML is taken as a string, so -c model=gpt-6.2-sol
// needs no quotes. Only the first "=" cuts: a value may have more.
//
// A key is cut at every dot, quotes or not: a key with a dot in it, such
// as a path in projects."/src/v1.2", cannot be set this way. Codex has the
// same rule (CliConfigOverrides, utils/cli/src/config_override.rs).
func ParseOverride(s string) (Override, error) {
	key, raw, ok := strings.Cut(s, "=")
	if !ok {
		return Override{}, fmt.Errorf("-c %s: want key=value", s)
	}
	key, raw = strings.TrimSpace(key), strings.TrimSpace(raw)
	if key == "" {
		return Override{}, fmt.Errorf("-c %s: the key is empty", s)
	}
	path := strings.Split(key, ".")
	for _, p := range path {
		if p == "" {
			return Override{}, fmt.Errorf("-c %s: %q has an empty part", s, key)
		}
	}
	return Override{Path: path, Value: ParseValue(raw)}, nil
}

// ParseValue reads raw as a TOML value; if it is not one, it is a string,
// without the quotes around it, if any.
func ParseValue(raw string) any {
	var t map[string]any
	if err := toml.Unmarshal([]byte("v = "+raw), &t); err == nil {
		return t["v"]
	}
	return strings.Trim(raw, `"'`)
}

// FlagsLayer is the layer the command line makes: the overrides, one after
// the other, so that a later one wins over an earlier one.
func FlagsLayer(overrides []Override) Layer {
	v := map[string]any{}
	for _, o := range overrides {
		set(v, o.Path, o.Value)
	}
	return Layer{Kind: Flags, Values: v}
}

// set sets path to value in t, making the tables on the way; a value on
// the way that is not a table is replaced by one.
func set(t map[string]any, path []string, value any) {
	for _, k := range path[:len(path)-1] {
		sub, ok := t[k].(map[string]any)
		if !ok {
			sub = map[string]any{}
			t[k] = sub
		}
		t = sub
	}
	t[path[len(path)-1]] = value
}

// Overrides is a flag.Value for -c, given any number of times.
type Overrides []Override

func (o *Overrides) String() string {
	parts := make([]string, len(*o))
	for i, ov := range *o {
		parts[i] = KeyPath(ov.Path) + "=" + Format(ov.Value)
	}
	return strings.Join(parts, " ")
}

// Set adds one -c.
func (o *Overrides) Set(s string) error {
	ov, err := ParseOverride(s)
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "-c "+s+": "))
	}
	*o = append(*o, ov)
	return nil
}
