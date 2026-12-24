package config

import "slices"

// Merge merges overlay into base, overlay winning: a table merges with the
// table below it, key by key, at any depth; any other value replaces what
// was there, an array too. Values of overlay go into base as they are, so
// base must be the only one to keep using them: Stack.Effective merges
// into a new table, and copies tables as it goes.
//
// Arrays replace, they do not add up: project_root_markers = [".hg"] in a
// project means "the root is marked by .hg", not ".git or .hg"; there is
// no rule for adding up that is right for every array. Codex merges the
// same way (merge_toml_values, config/src/merge.rs), with a few keys of
// its own handled apart; of those kcodex has one, the filters of
// shell_environment_policy (Lesson 53).
func Merge(base, overlay map[string]any) { mergeAt(base, overlay, nil) }

// mergeAt is Merge for the tables at path.
func mergeAt(base, overlay map[string]any, path []string) {
	switch {
	case slices.Equal(path, []string{shellEnvironmentKey}):
		displaceFilters(base, overlay)
	case slices.Equal(path, []string{shellEnvironmentKey, filtersKey}):
		displacePatterns(base, overlay)
	}
	for k, v := range overlay {
		sub, isTable := v.(map[string]any)
		if !isTable {
			base[k] = v
			continue
		}
		into, ok := base[k].(map[string]any)
		if !ok {
			// Nothing, or something that is not a table: the table
			// replaces it. A copy, so that a later merge into it
			// changes no layer.
			into = map[string]any{}
			base[k] = into
		}
		mergeAt(into, sub, append(path[:len(path):len(path)], k))
	}
}
