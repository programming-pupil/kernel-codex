package config

// Lesson 53: [shell_environment_policy], which of the program's variables
// the commands kcodex runs see (package shellenv).
//
// Its patterns are written one of two ways. The older, as two arrays:
//
//	exclude = ["AWS_*"]
//	include_only = ["PATH", "HOME"]
//
// The newer, as a table, pattern by pattern:
//
//	[shell_environment_policy.filters]
//	"AWS_*" = "exclude"
//	PATH = "include"
//
// The difference shows when layers merge (merge.go). An array replaces the
// one below it, whole: a layer that means to add one pattern drops the
// others. A table merges key by key: the layer adds its pattern, or
// changes one, and the rest stand. Patterns that differ only in case are
// one key, as they match the same names.
//
// A layer uses one way or the other (checkShellEnvironment), and one that
// uses the other way than the layers below drops their patterns: there is
// no telling what an array was to replace in a table. Codex has the same
// rules (config/src/shell_environment_policy.rs, merge.rs).

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/shellenv"
)

// ShellEnvironmentPolicy is the [shell_environment_policy] table: Codex's
// keys, but for experimental_use_profile, which Codex reads and nothing in
// it uses. kcodex warns about it as about any key it does not know.
type ShellEnvironmentPolicy struct {
	// Inherit is what a command's environment starts from. "": all.
	Inherit string `toml:"inherit" enum:"all,core,none"`
	// IgnoreDefaultExcludes, if false, drops the names with KEY, SECRET or
	// TOKEN in them. Not set: true, nothing is dropped.
	IgnoreDefaultExcludes *bool `toml:"ignore_default_excludes"`
	// Set are variables to set, whatever is inherited.
	Set map[string]string `toml:"set"`
	// Filters say, by pattern, whether the names that match it are dropped
	// ("exclude"), or kept ("include"): with one "include", what matches
	// none is dropped.
	Filters map[string]string `toml:"filters" enum:"include,exclude"`
	// Exclude and IncludeOnly are the older way to write Filters.
	Exclude     []string `toml:"exclude"`
	IncludeOnly []string `toml:"include_only"`
}

// Policy is p as package shellenv takes it.
func (p ShellEnvironmentPolicy) Policy() shellenv.Policy {
	out := shellenv.Policy{
		Inherit:         shellenv.Inherit(p.Inherit),
		DefaultExcludes: p.IgnoreDefaultExcludes != nil && !*p.IgnoreDefaultExcludes,
		Exclude:         p.Exclude,
		Set:             p.Set,
		IncludeOnly:     p.IncludeOnly,
	}
	for _, pattern := range sortedKeys(p.Filters) { // then no array is set: checkShellEnvironment
		if p.Filters[pattern] == "include" {
			out.IncludeOnly = append(out.IncludeOnly, pattern)
		} else {
			out.Exclude = append(out.Exclude, pattern)
		}
	}
	return out
}

// The keys of the policy that merge.go and checkShellEnvironment treat
// apart.
const (
	shellEnvironmentKey = "shell_environment_policy"
	filtersKey          = "filters"
)

// arrayKeys are the keys of the older way to write filters.
var arrayKeys = []string{"exclude", "include_only"}

// checkShellEnvironment checks the filters of each layer in force by
// itself: once the layers are merged, a layer that wrote them both ways,
// or one pattern twice, does not show. Codex checks its layers before it
// merges them too (validate_enabled_config_layers).
func (s *Stack) checkShellEnvironment() error {
	for i := range s.Layers {
		l := &s.Layers[i]
		p, ok := l.Values[shellEnvironmentKey].(map[string]any)
		if !ok || l.Disabled != "" {
			continue
		}
		if err := checkFilters(p); err != nil {
			return fmt.Errorf("config: %s (%s): %w", shellEnvironmentKey, l.Name(), err)
		}
	}
	return nil
}

// checkFilters checks the filters of one layer's policy. Codex's words.
func checkFilters(p map[string]any) error {
	filters, ok := p[filtersKey]
	if !ok {
		return nil
	}
	for _, k := range arrayKeys {
		if _, ok := p[k]; ok {
			return errors.New("cannot mix `filters` with legacy `exclude` or `include_only`")
		}
	}
	seen := map[string]bool{}
	t, _ := filters.(map[string]any) // not a table: Values says so
	for _, pattern := range sortedKeys(t) {
		k := strings.ToLower(pattern)
		if seen[k] {
			return fmt.Errorf("duplicate shell environment filter `%s` ignoring case", pattern)
		}
		seen[k] = true
	}
	return nil
}

// displaceFilters makes room in base, the policy of the layers below, for
// overlay, a higher layer's, before the two merge: the filters written the
// other way go. If overlay has none, base keeps its own.
func displaceFilters(base, overlay map[string]any) {
	if _, ok := overlay[filtersKey]; ok {
		for _, k := range arrayKeys {
			delete(base, k)
		}
		return
	}
	for _, k := range arrayKeys {
		if _, ok := overlay[k]; ok {
			delete(base, filtersKey)
		}
	}
}

// displacePatterns takes out of base, the filters of the layers below, the
// patterns that overlay, a higher layer's, has under another case. The one
// left is written as the higher layer wrote it, so Origins finds the layer
// it is from. Codex makes them all lowercase instead.
func displacePatterns(base, overlay map[string]any) {
	for pattern := range overlay {
		k := strings.ToLower(pattern) // as checkFilters
		for old := range base {
			if old != pattern && strings.ToLower(old) == k {
				delete(base, old)
			}
		}
	}
}

// displacedBy is the highest layer above the layer user whose filters took
// the filter at path, a pattern or an array of them, out of force; nil if
// none did, or path is no filter. The layer need not have the path: that
// it writes its filters the other way is enough. Codex:
// find_effective_layer (app-server/src/config_manager_service.rs).
func (s *Stack) displacedBy(user int, path []string) *Layer {
	if len(path) < 2 || path[0] != shellEnvironmentKey || path[1] != filtersKey && !slices.Contains(arrayKeys, path[1]) {
		return nil
	}
	for i := len(s.Layers) - 1; i > user; i-- {
		l := &s.Layers[i]
		overlay, ok := l.Values[shellEnvironmentKey].(map[string]any)
		if !ok || l.Disabled != "" {
			continue
		}
		t := map[string]any{}
		setPath(t, path, true)
		Merge(t, map[string]any{shellEnvironmentKey: overlay})
		if v, ok := lookup(t, path); !ok || v != true {
			return l
		}
	}
	return nil
}
